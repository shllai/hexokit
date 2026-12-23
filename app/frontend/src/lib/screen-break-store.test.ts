import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import {
  _resetForTests,
  EASTER_EGGS_STORAGE_KEY,
  easterEggsEnabled,
  fire,
  dismiss,
  finish,
  getState,
  PEEK_KEY,
  readEasterEggsEnabled,
  setEasterEggsEnabled,
  SMASH_KEY,
  subscribe,
  useEasterEggsEnabled,
  writeEasterEggsEnabled,
} from "./screen-break-store";

function stubMotion(reduced: boolean) {
  vi.stubGlobal(
    "matchMedia",
    vi.fn().mockImplementation((query: string) => ({
      matches: reduced && query === "(prefers-reduced-motion: reduce)",
      media: query,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })),
  );
}

function stubWidth(width: number) {
  Object.defineProperty(window, "innerWidth", { configurable: true, value: width });
}

describe("screen-break store", () => {
  beforeEach(() => {
    _resetForTests();
    localStorage.clear();
    stubMotion(false);
    stubWidth(1280);
  });
  afterEach(() => {
    cleanup();
    delete window.runkitShell;
    _resetForTests();
    localStorage.clear();
    vi.unstubAllGlobals();
  });

  it("fire starts a flight with impact/radius/viewport and notifies subscribers", () => {
    const seen: (string | null)[] = [];
    subscribe(() => seen.push(getState().flight?.egg ?? null));
    expect(fire("smash", { force: true })).toBe(true);
    const flight = getState().flight;
    expect(flight?.egg).toBe("smash");
    expect(flight?.R).toBeCloseTo(134.4);
    expect(flight?.W).toBe(1280);
    expect(flight?.P.x).toBeGreaterThanOrEqual(320);
    expect(flight?.P.x).toBeLessThanOrEqual(960);
    expect(seen).toEqual(["smash"]);
  });

  it("reduced motion: fire returns false, no flight, nothing stored", () => {
    stubMotion(true);
    expect(fire("smash", { identity: "984" })).toBe(false);
    expect(getState().flight).toBeNull();
    expect(localStorage.getItem(SMASH_KEY)).toBeNull();
  });

  it("viewport below 640 px: fire returns false", () => {
    stubWidth(500);
    expect(fire("peek", { force: true })).toBe(false);
    expect(getState().flight).toBeNull();
  });

  it("a second fire while in flight is dropped, not queued", () => {
    expect(fire("smash", { force: true })).toBe(true);
    expect(fire("peek", { force: true })).toBe(false);
    expect(getState().flight?.egg).toBe("smash");
  });

  it("once per identity: the stored value never fires again", () => {
    expect(fire("smash", { identity: "984" })).toBe(true);
    expect(localStorage.getItem(SMASH_KEY)).toBe("984");
    finish();
    expect(fire("smash", { identity: "984" })).toBe(false);
    expect(getState().flight).toBeNull();
    // A different identity still fires.
    expect(fire("smash", { identity: "985" })).toBe(true);
    expect(localStorage.getItem(SMASH_KEY)).toBe("985");
  });

  it("identity is written before the flight starts (observable mid-fire)", () => {
    let observedDuringFire: string | null = null;
    subscribe(() => {
      observedDuringFire = localStorage.getItem(PEEK_KEY);
    });
    expect(fire("peek", { identity: "run-kit@3.9.0" })).toBe(true);
    expect(observedDuringFire).toBe("run-kit@3.9.0");
  });

  it("force bypasses the identity check and writes nothing", () => {
    localStorage.setItem(SMASH_KEY, "984");
    expect(fire("smash", { force: true, identity: "984" })).toBe(true);
    expect(localStorage.getItem(SMASH_KEY)).toBe("984");
  });

  it("disabled: a non-force fire returns false and writes no identity", () => {
    setEasterEggsEnabled(false);
    expect(fire("smash", { identity: "1" })).toBe(false);
    expect(getState().flight).toBeNull();
    expect(localStorage.getItem(SMASH_KEY)).toBeNull();
  });

  it("disabled: a force fire still starts and writes nothing", () => {
    setEasterEggsEnabled(false);
    expect(fire("smash", { force: true })).toBe(true);
    expect(getState().flight?.egg).toBe("smash");
    expect(localStorage.getItem(SMASH_KEY)).toBeNull();
  });

  it("re-enabling lets the same identity fire — a gated fire consumed nothing", () => {
    setEasterEggsEnabled(false);
    expect(fire("smash", { identity: "1" })).toBe(false);
    setEasterEggsEnabled(true);
    expect(fire("smash", { identity: "1" })).toBe(true);
    expect(localStorage.getItem(SMASH_KEY)).toBe("1");
  });

  it("_resetForTests restores the enabled default", () => {
    setEasterEggsEnabled(false);
    expect(easterEggsEnabled()).toBe(false);
    _resetForTests();
    expect(easterEggsEnabled()).toBe(true);
  });

  it("readEasterEggsEnabled defaults to true and respects hexokit-easter-eggs", () => {
    expect(readEasterEggsEnabled()).toBe(true);
    localStorage.setItem(EASTER_EGGS_STORAGE_KEY, "false");
    expect(readEasterEggsEnabled()).toBe(false);
    localStorage.setItem(EASTER_EGGS_STORAGE_KEY, "true");
    expect(readEasterEggsEnabled()).toBe(true);
    localStorage.setItem(EASTER_EGGS_STORAGE_KEY, "bogus");
    expect(readEasterEggsEnabled()).toBe(true);
  });

  it("useEasterEggsEnabled reads/writes localStorage and syncs Desktop App broadcasts", async () => {
    const { result, unmount } = renderHook(() => useEasterEggsEnabled());
    expect(result.current[0]).toBe(true);
    act(() => result.current[1](false));
    expect(result.current[0]).toBe(false);
    expect(easterEggsEnabled()).toBe(false);
    expect(localStorage.getItem(EASTER_EGGS_STORAGE_KEY)).toBe("false");
    unmount();

    // Desktop App mode: reads prefs.json and reacts to broadcasts.
    localStorage.clear();
    _resetForTests();
    let push: (payload: unknown) => void = () => {};
    const set = vi.fn().mockResolvedValue({ ok: true });
    window.runkitShell = {
      version: "test",
      platform: "linux",
      prefs: {
        get: async () => ({ ok: true, prefs: { viewer: { easterEggs: false } } }),
        set,
        seed: vi.fn().mockResolvedValue({ ok: true }),
        onViewerChange: (cb: typeof push) => {
          push = cb;
          return () => {};
        },
      },
    };
    const hook = renderHook(() => useEasterEggsEnabled());
    await waitFor(() => expect(hook.result.current[0]).toBe(false));
    act(() => push({ viewer: { easterEggs: true } }));
    expect(hook.result.current[0]).toBe(true);
    act(() => writeEasterEggsEnabled(false));
    expect(set).toHaveBeenCalledWith("viewer.easterEggs", false);
    expect(easterEggsEnabled()).toBe(false);
  });

  it("a throwing localStorage neither blocks nor breaks the fire", () => {
    const get = vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("denied");
    });
    const set = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("denied");
    });
    expect(fire("peek", { identity: "run-kit@3.9.0" })).toBe(true);
    expect(getState().flight?.egg).toBe("peek");
    get.mockRestore();
    set.mockRestore();
  });

  it("dismiss stamps the flight once; without a flight it is a no-op", () => {
    expect(dismiss()).toBe(false);
    fire("smash", { force: true });
    expect(getState().flight!.dismissedAt).toBeUndefined();
    expect(dismiss()).toBe(true);
    const stamp = getState().flight!.dismissedAt;
    expect(typeof stamp).toBe("number");
    expect(dismiss()).toBe(false);
    expect(getState().flight!.dismissedAt).toBe(stamp);
  });

  it("finish clears the flight and notifies subscribers", () => {
    const seen: number[] = [];
    subscribe(() => seen.push(1));
    fire("smash", { force: true });
    finish();
    expect(getState().flight).toBeNull();
    expect(seen).toHaveLength(2);
    // finish with no flight is a no-op.
    finish();
    expect(seen).toHaveLength(2);
  });
});
