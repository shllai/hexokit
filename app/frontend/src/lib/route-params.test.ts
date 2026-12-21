import { describe, it, expect } from "vitest";
import {
  decodeRouteModeKey,
  decodeTerminalRouteKey,
  extractRouteModeKey,
  extractServerFromMatches,
  extractTerminalRouteKey,
  extractWindowFromMatches,
} from "./route-params";

describe("route-params selectors", () => {
  it("extracts server and window params from deepest match first", () => {
    const matches = [
      { params: {} },
      { params: { server: "srv-a" } },
      { params: { server: "srv-a", window: "@4" } },
    ];
    expect(extractServerFromMatches(matches)).toBe("srv-a");
    expect(extractWindowFromMatches(matches)).toBe("@4");
    expect(extractWindowFromMatches(undefined)).toBeUndefined();
  });

  it("encodes and decodes route mode keys stably across same-server tab switches", () => {
    const tabA = extractRouteModeKey([
      { params: { server: "srv-a" } },
      { params: { server: "srv-a", window: "@1" } },
    ]);
    const tabB = extractRouteModeKey([
      { params: { server: "srv-a" } },
      { params: { server: "srv-a", window: "@2" } },
    ]);
    expect(tabA).toBe(tabB);
    expect(decodeRouteModeKey(tabA)).toEqual({
      serverParam: "srv-a",
      hasWindow: true,
      boardParam: undefined,
    });

    const boardKey = extractRouteModeKey([{ params: { name: "ops" } }]);
    expect(decodeRouteModeKey(boardKey)).toEqual({
      serverParam: undefined,
      hasWindow: false,
      boardParam: "ops",
    });
  });

  it("collapses terminal route params and search keys into one primitive selector", () => {
    const key = extractTerminalRouteKey([
      { params: { server: "srv-a" }, search: {} },
      {
        params: { server: "srv-a", window: "@7" },
        search: { pop: "@7/tty", tab: "cron", layout: "h(tty,code)", view: "tty", panel: "code" },
      },
    ]);
    expect(decodeTerminalRouteKey(key)).toEqual({
      serverParam: "srv-a",
      windowParam: "@7",
      searchPop: "@7/tty",
      searchTab: "cron",
      searchLayout: "h(tty,code)",
      searchView: "tty",
      searchPanel: "code",
    });
  });

  it("drops invalid tab search values while decoding terminal route keys", () => {
    const key = extractTerminalRouteKey([
      { params: { server: "srv-a", window: "@3" }, search: { tab: "bogus" } },
    ]);
    expect(decodeTerminalRouteKey(key)).toEqual({
      serverParam: "srv-a",
      windowParam: "@3",
      searchPop: undefined,
      searchTab: undefined,
      searchLayout: undefined,
      searchView: undefined,
      searchPanel: undefined,
    });
  });
});
