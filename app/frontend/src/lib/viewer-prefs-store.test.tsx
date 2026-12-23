import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useQuakeOpacity } from "./quake-terminal";
import { isShellNotificationsEnabled } from "./shell-notifications";
import {
  EASTER_EGGS_STORAGE_KEY,
  LEGACY_QUAKE_OPACITY_KEY,
  PANEL_BOARDS_HEIGHT_KEY,
  PANEL_BOARDS_OPEN_KEY,
  PANEL_SERVER_HEIGHT_KEY,
  PANEL_SERVER_OPEN_KEY,
  QUAKE_OPACITY_KEY,
  SESSIONS_SCOPE_STORAGE_KEY,
  SHELL_NOTIFICATIONS_KEY,
  SIDEBAR_OPEN_STORAGE_KEY,
  SIDEBAR_SECTION_BOARDS_KEY,
  SIDEBAR_SECTION_PANE_KEY,
  SIDEBAR_WIDTH_STORAGE_KEY,
  STATUS_BADGE_STYLE_KEY,
  TERMINAL_FONT_STORAGE_KEY,
  THEME_DARK_STORAGE_KEY,
  THEME_LIGHT_STORAGE_KEY,
  THEME_STORAGE_KEY,
} from "./viewer-prefs-cache";
import { useViewerPrefs, writeViewerPref } from "./viewer-prefs-store";

type Registration = "working" | "missing" | "throwing" | "no disposer";

function shell(initial: object, registration: Registration = "working") {
  let push: (payload: unknown) => void = () => {};
  const dispose = vi.fn();
  const set = vi.fn().mockResolvedValue({ ok: true });
  const seed = vi.fn().mockResolvedValue({ ok: true });
  const onViewerChange = (receive: typeof push) => {
    push = receive;
    if (registration !== "working") {
      push({ viewer: { quakeOpacity: 1, shellNotifications: true } });
      if (registration === "throwing") throw new Error("registration failed");
      return;
    }
    return dispose;
  };
  window.runkitShell = {
    version: "test",
    platform: "linux",
    prefs: {
      get: async () => ({ ok: true, prefs: { viewer: initial } }),
      set,
      seed,
      ...(registration === "missing" ? {} : { onViewerChange }),
    },
  };
  return { set, seed, dispose, push: (viewer: object) => push({ viewer }) };
}

describe("notifications and opacity viewer preferences", () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    delete window.runkitShell;
    localStorage.clear();
  });

  it.each<Registration>(["missing", "throwing", "no disposer"])(
    "uses the original seed shape and local values when registration is %s",
    async (registration) => {
      localStorage.setItem(TERMINAL_FONT_STORAGE_KEY, "16");
      localStorage.setItem(SIDEBAR_OPEN_STORAGE_KEY, "true");
      localStorage.setItem(SIDEBAR_WIDTH_STORAGE_KEY, "240");
      localStorage.setItem(QUAKE_OPACITY_KEY, "0.7");
      const app = shell({ quakeOpacity: 1, shellNotifications: true }, registration);
      const { result } = renderHook(() => ({ viewer: useViewerPrefs(), opacity: useQuakeOpacity() }));
      await waitFor(() => expect(app.seed).toHaveBeenCalledExactlyOnceWith({
        terminalFontSize: 16, sidebarOpen: true, sidebarWidth: 240,
      }));
      act(() => app.push({ quakeOpacity: 1, shellNotifications: true }));
      expect(result.current.viewer.sharesNotificationsAndOpacity).toBe(false);
      expect(result.current.opacity[0]).toBe(0.7);
      expect(isShellNotificationsEnabled()).toBe(false);
      act(() => result.current.opacity[1](0.8));
      expect(localStorage.getItem(QUAKE_OPACITY_KEY)).toBe("0.8");
      expect(app.set).not.toHaveBeenCalled();
    },
  );

  it("seeds the retired opacity and enabled notifications, then echoes the confirmed values", async () => {
    localStorage.setItem(LEGACY_QUAKE_OPACITY_KEY, "0.75");
    localStorage.setItem(SHELL_NOTIFICATIONS_KEY, "on");
    const app = shell({});
    const { result, unmount } = renderHook(() => ({ viewer: useViewerPrefs(), opacity: useQuakeOpacity() }));
    expect(result.current.opacity[0]).toBe(0.75);
    await waitFor(() => expect(app.seed).toHaveBeenCalledExactlyOnceWith({
      quakeOpacity: 0.75, shellNotifications: true,
    }));
    act(() => app.push({ quakeOpacity: 0.85, shellNotifications: false }));
    expect(result.current.viewer.sharesNotificationsAndOpacity).toBe(true);
    expect(result.current.opacity[0]).toBe(0.85);
    expect(localStorage.getItem(QUAKE_OPACITY_KEY)).toBe("0.85");
    expect(localStorage.getItem(LEGACY_QUAKE_OPACITY_KEY)).toBeNull();
    expect(localStorage.getItem(SHELL_NOTIFICATIONS_KEY)).toBeNull();
    unmount();
    expect(app.dispose).toHaveBeenCalledOnce();
  });

  it("keeps app defaults when the cache has no seed, even if a legacy page writes later", async () => {
    localStorage.setItem(QUAKE_OPACITY_KEY, "invalid");
    const app = shell({});
    const { result } = renderHook(() => ({ viewer: useViewerPrefs(), opacity: useQuakeOpacity() }));
    await waitFor(() => expect(result.current.viewer.confirmed).toEqual({}));
    expect(app.seed).not.toHaveBeenCalled();
    localStorage.setItem(SHELL_NOTIFICATIONS_KEY, "on");
    localStorage.setItem(QUAKE_OPACITY_KEY, "0.75");
    act(() => window.dispatchEvent(new StorageEvent("storage", { key: QUAKE_OPACITY_KEY, newValue: "0.75" })));
    expect(result.current.opacity[0]).toBe(0.95);
    expect(isShellNotificationsEnabled()).toBe(false);
  });

  it("shows confirmed app values even when localStorage is blocked", async () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new Error("blocked"); });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("blocked"); });
    const app = shell({ quakeOpacity: 0.75, shellNotifications: true });
    const { result } = renderHook(useQuakeOpacity);
    await waitFor(() => expect(result.current[0]).toBe(0.75));
    expect(isShellNotificationsEnabled()).toBe(true);
    expect(app.seed).not.toHaveBeenCalled();
  });

  it("keeps the latest slider edit visible through older confirmations and cache events", async () => {
    const app = shell({ quakeOpacity: 0.95 });
    const finish: (() => void)[] = [];
    app.set.mockImplementation(() => new Promise((resolve) => {
      finish.push(() => resolve({ ok: true }));
    }));
    const { result } = renderHook(useQuakeOpacity);
    await waitFor(() => expect(localStorage.getItem(QUAKE_OPACITY_KEY)).toBe("0.95"));
    act(() => {
      result.current[1](0.7);
      result.current[1](0.65);
    });
    expect(app.set.mock.calls).toEqual([["viewer.quakeOpacity", 0.7], ["viewer.quakeOpacity", 0.65]]);
    expect(result.current[0]).toBe(0.65);
    await act(async () => {
      app.push({ quakeOpacity: 0.7 });
      window.dispatchEvent(new StorageEvent("storage", { key: QUAKE_OPACITY_KEY, newValue: "0.7" }));
      finish[0]();
    });
    expect(result.current[0]).toBe(0.65);
    await act(async () => {
      app.push({ quakeOpacity: 0.65 });
      finish[1]();
    });
    expect(result.current[0]).toBe(0.65);
  });

  it("seeds and echoes left-panel section visibility, panel open, panel height, and sessions scope", async () => {
    localStorage.setItem(SIDEBAR_SECTION_PANE_KEY, "true");
    localStorage.setItem(PANEL_SERVER_OPEN_KEY, "false");
    localStorage.setItem(PANEL_SERVER_HEIGHT_KEY, "140");
    localStorage.setItem(SESSIONS_SCOPE_STORAGE_KEY, "all");
    const app = shell({});
    const { result } = renderHook(() => useViewerPrefs());
    await waitFor(() =>
      expect(app.seed).toHaveBeenCalledExactlyOnceWith({
        sidebarSectionPane: true,
        panelServerOpen: false,
        panelServerHeight: 140,
        sessionsScope: "all",
      }),
    );
    expect(result.current.sharesSidebarLayout).toBe(true);
    act(() =>
      app.push({
        sidebarSectionBoards: false,
        panelBoardsOpen: false,
        panelBoardsHeight: 96,
        sessionsScope: "current",
      }),
    );
    expect(result.current.effective.sidebarSectionBoards).toBe(false);
    expect(result.current.effective.panelBoardsOpen).toBe(false);
    expect(result.current.effective.panelBoardsHeight).toBe(96);
    expect(result.current.effective.sessionsScope).toBe("current");
    expect(localStorage.getItem(SIDEBAR_SECTION_BOARDS_KEY)).toBe("false");
    expect(localStorage.getItem(PANEL_BOARDS_OPEN_KEY)).toBe("false");
    expect(localStorage.getItem(PANEL_BOARDS_HEIGHT_KEY)).toBe("96");
    expect(localStorage.getItem(SESSIONS_SCOPE_STORAGE_KEY)).toBe("current");
  });

  it("retries seed with legacy keys and falls back to local writes when an older shell rejects sidebar layout keys", async () => {
    localStorage.setItem(SIDEBAR_WIDTH_STORAGE_KEY, "260");
    localStorage.setItem(SIDEBAR_SECTION_PANE_KEY, "true");
    const app = shell({});
    app.seed.mockImplementation(async (entries: Record<string, unknown>) => ({
      ok: !("sidebarSectionPane" in entries),
    }));
    app.set.mockImplementation(async (key: string) => ({
      ok: key !== "viewer.panelServerHeight",
    }));
    const { result } = renderHook(() => useViewerPrefs());
    await waitFor(() => expect(app.seed).toHaveBeenCalledTimes(2));
    expect(app.seed).toHaveBeenNthCalledWith(1, {
      sidebarWidth: 260,
      sidebarSectionPane: true,
    });
    expect(app.seed).toHaveBeenNthCalledWith(2, {
      sidebarWidth: 260,
    });
    expect(result.current.sharesSidebarLayout).toBe(false);

    const useLocal = vi.fn();
    act(() => writeViewerPref("panelServerHeight", 180, useLocal));
    expect(useLocal).toHaveBeenCalledOnce();
    expect(app.set).not.toHaveBeenCalled();
  });

  it("seeds and echoes theme, statusBadgeStyle, and easterEggs across hosts", async () => {
    localStorage.setItem(THEME_STORAGE_KEY, "dracula");
    localStorage.setItem(THEME_DARK_STORAGE_KEY, "dracula");
    localStorage.setItem(THEME_LIGHT_STORAGE_KEY, "solarized-light");
    localStorage.setItem(STATUS_BADGE_STYLE_KEY, "matrix4");
    localStorage.setItem(EASTER_EGGS_STORAGE_KEY, "false");
    const app = shell({});
    const { result } = renderHook(() => useViewerPrefs());
    await waitFor(() =>
      expect(app.seed).toHaveBeenCalledExactlyOnceWith({
        theme: "dracula",
        themeDark: "dracula",
        themeLight: "solarized-light",
        statusBadgeStyle: "matrix4",
        easterEggs: false,
      }),
    );
    expect(result.current.sharesAppearancePrefs).toBe(true);
    act(() =>
      app.push({
        theme: "nord",
        themeDark: "nord",
        themeLight: "github-light",
        statusBadgeStyle: "matrix3",
        easterEggs: true,
      }),
    );
    expect(result.current.effective.theme).toBe("nord");
    expect(result.current.effective.themeDark).toBe("nord");
    expect(result.current.effective.themeLight).toBe("github-light");
    expect(result.current.effective.statusBadgeStyle).toBe("matrix3");
    expect(result.current.effective.easterEggs).toBe(true);
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe("nord");
    expect(localStorage.getItem(THEME_DARK_STORAGE_KEY)).toBe("nord");
    expect(localStorage.getItem(THEME_LIGHT_STORAGE_KEY)).toBe("github-light");
    expect(localStorage.getItem(STATUS_BADGE_STYLE_KEY)).toBe("matrix3");
    expect(localStorage.getItem(EASTER_EGGS_STORAGE_KEY)).toBe("true");
  });

  it("retries seed without appearance keys and falls back to local writes when an older shell rejects appearance keys", async () => {
    localStorage.setItem(SIDEBAR_SECTION_PANE_KEY, "true");
    localStorage.setItem(THEME_STORAGE_KEY, "dracula");
    localStorage.setItem(STATUS_BADGE_STYLE_KEY, "matrix4");
    const app = shell({});
    app.seed.mockImplementation(async (entries: Record<string, unknown>) => ({
      ok: !("theme" in entries) && !("statusBadgeStyle" in entries),
    }));
    app.set.mockImplementation(async (key: string) => ({
      ok: key !== "viewer.easterEggs",
    }));
    const { result } = renderHook(() => useViewerPrefs());
    await waitFor(() => expect(app.seed).toHaveBeenCalledTimes(2));
    expect(app.seed).toHaveBeenNthCalledWith(1, {
      sidebarSectionPane: true,
      theme: "dracula",
      statusBadgeStyle: "matrix4",
    });
    expect(app.seed).toHaveBeenNthCalledWith(2, {
      sidebarSectionPane: true,
    });
    expect(result.current.sharesSidebarLayout).toBe(true);
    expect(result.current.sharesAppearancePrefs).toBe(false);

    const useLocal = vi.fn();
    act(() => writeViewerPref("theme", "nord", useLocal));
    expect(useLocal).toHaveBeenCalledOnce();
    expect(app.set).not.toHaveBeenCalled();
  });

  it("flips sharesAppearancePrefs false and calls useLocal when an older shell rejects an appearance write", async () => {
    const app = shell({ theme: "dracula", sidebarOpen: true });
    app.set.mockResolvedValue({ ok: false });
    const { result } = renderHook(() => useViewerPrefs());
    await waitFor(() => expect(result.current.confirmed).toEqual({ theme: "dracula", sidebarOpen: true }));
    const useLocal = vi.fn();
    await act(async () => {
      writeViewerPref("theme", "nord", useLocal);
    });
    expect(app.set).toHaveBeenCalledWith("viewer.theme", "nord");
    expect(result.current.sharesAppearancePrefs).toBe(false);
    expect(result.current.confirmed).toEqual({ sidebarOpen: true });
    expect(useLocal).toHaveBeenCalledOnce();
  });
});
