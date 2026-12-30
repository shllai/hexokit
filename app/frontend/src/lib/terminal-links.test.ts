import { describe, it, expect, vi, afterEach } from "vitest";
import { planRoutePath } from "./plan-address";
import {
  TERMINAL_LINK_CARD_CURSOR_INSET_PX,
  TERMINAL_LINK_CARD_GAP_PX,
  TERMINAL_LINK_EVENT,
  classifyTerminalLink,
  shouldShowLinkCardUriHeader,
  isExternalLinkClick,
  isSameTerminalLink,
  externalLinkModifierLabel,
  clampLinkCardPosition,
  isTerminalLinkOpenDetail,
  dispatchTerminalLink,
  terminalLinkHostLabel,
} from "./terminal-links";

describe("classifyTerminalLink", () => {
  const selfOrigins = ["https://hk-loom2.tail1234.ts.net", "http://127.0.0.1:6123"];
  const remoteHosts = [
    {
      id: "host-mac",
      name: "macbook",
      url: "http://127.0.0.1:6123",
      canonicalUrl: "https://hk-mac.tail1234.ts.net",
    },
  ];

  it("classifies same-host canonical tab URLs as self tab", () => {
    expect(
      classifyTerminalLink("https://hk-loom2.tail1234.ts.net/work/@5", selfOrigins, remoteHosts),
    ).toEqual({
      kind: "tab",
      scope: "self",
      server: "work",
      windowId: "@5",
      paneId: undefined,
      chip: "work / @5",
    });
  });

  it("classifies same-host canonical tab URLs with pane and surface fragments", () => {
    expect(
      classifyTerminalLink("https://hk-loom2.tail1234.ts.net/work/5#%12", selfOrigins, remoteHosts),
    ).toEqual({
      kind: "tab",
      scope: "self",
      server: "work",
      windowId: "@5",
      paneId: "%12",
      surface: undefined,
      index: undefined,
      chip: "work / @5",
    });

    expect(
      classifyTerminalLink("https://hk-loom2.tail1234.ts.net/work/5#web/2", selfOrigins, remoteHosts),
    ).toEqual({
      kind: "tab",
      scope: "self",
      server: "work",
      windowId: "@5",
      paneId: undefined,
      surface: "web",
      index: 2,
      chip: "work / @5",
    });

    expect(
      classifyTerminalLink("https://hk-mac.tail1234.ts.net/dev/@9#code", selfOrigins, remoteHosts),
    ).toEqual({
      kind: "tab",
      scope: "remote",
      server: "dev",
      windowId: "@9",
      paneId: undefined,
      surface: "code",
      index: undefined,
      hostId: "host-mac",
      chip: "macbook › dev / @9",
    });
  });

  it("classifies registered remote-host canonical tab URLs as remote tab", () => {
    expect(
      classifyTerminalLink("https://hk-mac.tail1234.ts.net/dev/@9", selfOrigins, remoteHosts),
    ).toEqual({
      kind: "tab",
      scope: "remote",
      server: "dev",
      windowId: "@9",
      paneId: undefined,
      hostId: "host-mac",
      chip: "macbook › dev / @9",
    });
  });

  it("classifies unregistered tab-shaped URLs as external", () => {
    expect(
      classifyTerminalLink("https://unknown.tail1234.ts.net/work/@5", selfOrigins, remoteHosts),
    ).toEqual({
      kind: "external",
      chip: "external",
    });
  });

  it("classifies loopback URLs as proxy with port chip", () => {
    expect(classifyTerminalLink("http://localhost:5173/dashboard", selfOrigins)).toEqual({
      kind: "proxy",
      port: "5173",
      chip: ":5173 proxy",
    });
    expect(classifyTerminalLink("http://127.0.0.1:3000/", selfOrigins)).toEqual({
      kind: "proxy",
      port: "3000",
      chip: ":3000 proxy",
    });
    expect(classifyTerminalLink("http://[::1]:8080/api", selfOrigins)).toEqual({
      kind: "proxy",
      port: "8080",
      chip: ":8080 proxy",
    });
  });

  it("classifies public URLs as external", () => {
    expect(
      classifyTerminalLink("https://github.com/sahil87/hexokit/pull/1394", selfOrigins),
    ).toEqual({
      kind: "external",
      chip: "external",
    });
  });

  it("classifies same-host plan URLs across canonical, loopback, and Desktop Shell origins before proxy/tab fallbacks", () => {
    const syntheticSelf = ["https://hk-alpha.example.test", "http://127.0.0.1:6123"];
    const shellHosts = [
      {
        id: "host-local",
        name: "alpha",
        url: "http://127.0.0.1:6123",
        canonicalUrl: "https://hk-alpha.example.test",
        current: true,
        active: true,
      },
      {
        id: "host-beta",
        name: "beta",
        url: "https://hk-beta.example.test",
        canonicalUrl: "https://hk-beta.example.test",
        current: false,
        active: false,
      },
    ];

    expect(
      classifyTerminalLink("https://hk-alpha.example.test/plan/70174c527c42", syntheticSelf, shellHosts),
    ).toEqual({
      kind: "plan",
      scope: "self",
      planId: "70174c527c42",
      search: {},
      hash: undefined,
      chip: "plan",
    });

    // Uppercase host, default port, trailing slash, supported query & hash deep links.
    expect(
      classifyTerminalLink(
        "HTTPS://HK-ALPHA.example.test:443/plan/70174c527c42/?plan=queue&extra=1#SHL-181",
        syntheticSelf,
        shellHosts,
      ),
    ).toEqual({
      kind: "plan",
      scope: "self",
      planId: "70174c527c42",
      search: { plan: "queue" },
      hash: "SHL-181",
      chip: "plan",
    });

    // Loopback current origin and same-port loopback aliases classify as plan before proxy.
    for (const loopbackUri of [
      "http://127.0.0.1:6123/plan/70174c527c42#SHL-181",
      "http://localhost:6123/plan/70174c527c42#SHL-181",
      "http://[::1]:6123/plan/70174c527c42#SHL-181",
    ]) {
      expect(classifyTerminalLink(loopbackUri, syntheticSelf)).toEqual({
        kind: "plan",
        scope: "self",
        planId: "70174c527c42",
        search: {},
        hash: "SHL-181",
        chip: "plan",
      });
    }

    // Desktop Shell current host entry resolves self canonical URL even before tabLinkCtx.canonicalUrl populates.
    expect(
      classifyTerminalLink("https://hk-alpha.example.test/plan/70174c527c42", ["http://127.0.0.1:6123"], shellHosts),
    ).toEqual({
      kind: "plan",
      scope: "self",
      planId: "70174c527c42",
      search: {},
      hash: undefined,
      chip: "plan",
    });

    // All-numeric plan ID still classifies as plan rather than being hijacked as a tab URL.
    expect(
      classifyTerminalLink("https://hk-alpha.example.test/plan/701740527042", syntheticSelf),
    ).toEqual({
      kind: "plan",
      scope: "self",
      planId: "701740527042",
      search: {},
      hash: undefined,
      chip: "plan",
    });

    // Registered remote Desktop Shell host plan URL classifies as remote plan.
    expect(
      classifyTerminalLink("https://hk-beta.example.test/plan/70174c527c42?plan=queue#SHL-9", syntheticSelf, shellHosts),
    ).toEqual({
      kind: "plan",
      scope: "remote",
      planId: "70174c527c42",
      search: { plan: "queue" },
      hash: "SHL-9",
      hostId: "host-beta",
      chip: "beta › plan",
    });
  });

  it("leaves Linear links, unrelated hosts, other loopback ports, malformed plan paths, and tab URLs unchanged", () => {
    const syntheticSelf = ["https://hk-alpha.example.test", "http://127.0.0.1:6123"];

    expect(
      classifyTerminalLink("https://linear.app/shllai/project/grid-and-gmux-cutover-2fc4b7ba2235", syntheticSelf),
    ).toEqual({ kind: "external", chip: "external" });
    expect(
      classifyTerminalLink("https://linear.app/plan/70174c527c42", syntheticSelf),
    ).toEqual({ kind: "external", chip: "external" });
    expect(
      classifyTerminalLink("https://other.example.test/plan/70174c527c42", syntheticSelf),
    ).toEqual({ kind: "external", chip: "external" });

    // Different loopback port remains a proxy URL, not a plan route.
    expect(
      classifyTerminalLink("http://localhost:5173/plan/70174c527c42", syntheticSelf),
    ).toEqual({ kind: "proxy", port: "5173", chip: ":5173 proxy" });

    // Viewing a remote host must not match a non-current local host's loopback URL.
    expect(
      classifyTerminalLink(
        "http://127.0.0.1:6123/plan/70174c527c42",
        ["https://hk-beta.example.test"],
        [
          { id: "host-local", name: "local", url: "http://127.0.0.1:6123", current: false, active: false },
          { id: "host-beta", name: "beta", url: "https://hk-beta.example.test", current: true, active: true },
        ],
      ),
    ).toEqual({ kind: "proxy", port: "6123", chip: ":6123 proxy" });

    // Invalid or extra-segment plan paths do not classify as plans.
    for (const invalid of [
      "https://hk-alpha.example.test/plan/",
      "https://hk-alpha.example.test/plan/70174c527c42/extra",
      "https://hk-alpha.example.test/plan/70174c527c42//",
      "https://hk-alpha.example.test/plans/70174c527c42",
      "https://hk-alpha.example.test/plan/bad_id!",
      "https://user:pass@hk-alpha.example.test/plan/70174c527c42",
    ]) {
      expect(classifyTerminalLink(invalid, syntheticSelf)).toEqual({
        kind: "external",
        chip: "external",
      });
    }

    // Existing tab URLs (including @N) stay tabs.
    expect(
      classifyTerminalLink("https://hk-alpha.example.test/plan/@5", syntheticSelf),
    ).toEqual({
      kind: "tab",
      scope: "self",
      server: "plan",
      windowId: "@5",
      paneId: undefined,
      surface: undefined,
      index: undefined,
      chip: "plan / @5",
    });

    expect(planRoutePath("70174c527c42")).toBe("/plan/70174c527c42");
    expect(planRoutePath("70174c527c42", { plan: "queue" }, "SHL-181")).toBe(
      "/plan/70174c527c42?plan=queue#SHL-181",
    );
  });

  it("classifies file links before URL parsing with formatted location chips", () => {
    expect(
      classifyTerminalLink("app/frontend/src/app.tsx:42:10", selfOrigins, remoteHosts, {
        kind: "file",
        fileRef: { path: "app/frontend/src/app.tsx", line: 42, col: 10 },
      }),
    ).toEqual({
      kind: "file",
      path: "app/frontend/src/app.tsx",
      line: 42,
      col: 10,
      chip: "file :42:10",
    });

    expect(
      classifyTerminalLink("src/app.tsx:42", selfOrigins, remoteHosts, {
        kind: "file",
        fileRef: { path: "src/app.tsx", line: 42 },
      }),
    ).toEqual({
      kind: "file",
      path: "src/app.tsx",
      line: 42,
      col: undefined,
      chip: "file :42",
    });

    expect(
      classifyTerminalLink("./src/globals.css", selfOrigins, remoteHosts, {
        kind: "file",
        fileRef: { path: "./src/globals.css" },
      }),
    ).toEqual({
      kind: "file",
      path: "./src/globals.css",
      line: undefined,
      col: undefined,
      chip: "file",
    });
  });
});

describe("shouldShowLinkCardUriHeader (Option A Adaptive)", () => {
  const ext = { kind: "external" as const, chip: "external" };
  const proxy = { kind: "proxy" as const, port: "5173", chip: ":5173 proxy" };
  const tab = { kind: "tab" as const, scope: "self" as const, server: "work", windowId: "@5", chip: "work / @5" };
  const plan = { kind: "plan" as const, scope: "self" as const, planId: "70174c527c42", search: {}, chip: "plan" };
  const file = { kind: "file" as const, path: "src/app.tsx", line: 42, chip: "file :42" };

  it("hides header on single-line bare non-tab URLs and single-line file links", () => {
    expect(shouldShowLinkCardUriHeader({ kind: "bare", wrapped: false }, ext)).toBe(false);
    expect(shouldShowLinkCardUriHeader({ kind: "bare", wrapped: false }, proxy)).toBe(false);
    expect(shouldShowLinkCardUriHeader({ kind: "file", wrapped: false }, file)).toBe(false);
  });

  it("shows header on OSC 8 links, wrapped URLs, wrapped file links, canonical tab URLs, and plan URLs", () => {
    expect(shouldShowLinkCardUriHeader({ kind: "osc8", wrapped: false }, ext)).toBe(true);
    expect(shouldShowLinkCardUriHeader({ kind: "bare", wrapped: true }, ext)).toBe(true);
    expect(shouldShowLinkCardUriHeader({ kind: "file", wrapped: true }, file)).toBe(true);
    expect(shouldShowLinkCardUriHeader({ kind: "bare", wrapped: false }, tab)).toBe(true);
    expect(shouldShowLinkCardUriHeader({ kind: "bare", wrapped: false }, plan)).toBe(true);
    expect(shouldShowLinkCardUriHeader({ kind: "osc8", wrapped: false }, plan)).toBe(true);
  });
});

describe("isExternalLinkClick and externalLinkModifierLabel", () => {
  it("uses Cmd on macOS and Ctrl on other platforms, rejecting combined Cmd+Ctrl", () => {
    expect(isExternalLinkClick({ metaKey: true, ctrlKey: false }, "mac")).toBe(true);
    expect(isExternalLinkClick({ metaKey: false, ctrlKey: true }, "mac")).toBe(false);
    expect(isExternalLinkClick({ metaKey: true, ctrlKey: true }, "mac")).toBe(false);

    expect(isExternalLinkClick({ metaKey: false, ctrlKey: true }, "other")).toBe(true);
    expect(isExternalLinkClick({ metaKey: true, ctrlKey: false }, "other")).toBe(false);
    expect(isExternalLinkClick({ metaKey: true, ctrlKey: true }, "other")).toBe(false);

    expect(externalLinkModifierLabel("mac")).toBe("⌘");
    expect(externalLinkModifierLabel("other")).toBe("Ctrl");
  });
});

describe("isSameTerminalLink", () => {
  const base = { uri: "https://example.com", range: { start: { x: 1, y: 5 }, end: { x: 19, y: 5 } } };

  it("matches identical URI and buffer range and distinguishes adjacent rows with the same URI", () => {
    expect(isSameTerminalLink(base, { uri: "https://example.com", range: { start: { x: 1, y: 5 }, end: { x: 19, y: 5 } } })).toBe(
      true,
    );
    expect(isSameTerminalLink(base, { uri: "https://example.com", range: { start: { x: 1, y: 4 }, end: { x: 19, y: 4 } } })).toBe(
      false,
    );
    expect(isSameTerminalLink(base, null)).toBe(false);
  });
});

describe("clampLinkCardPosition", () => {
  const container = { width: 500, height: 300 };
  const card = { width: 240, height: 48 };

  it("places the card TERMINAL_LINK_CARD_GAP_PX above the anchor when space permits", () => {
    const pos = clampLinkCardPosition({ left: 100, top: 120, width: 180, height: 18 }, card, container);
    expect(pos).toEqual({ left: 100, top: 120 - 48 - TERMINAL_LINK_CARD_GAP_PX, placement: "above" });
  });

  it("flips below the anchor near the top edge", () => {
    const pos = clampLinkCardPosition({ left: 40, top: 20, width: 180, height: 18 }, card, container);
    expect(pos).toEqual({ left: 40, top: 20 + 18 + TERMINAL_LINK_CARD_GAP_PX, placement: "below" });
  });

  it("shifts horizontally to cover pointerX on wide or wrapped links while keeping anchor.left otherwise", () => {
    const wideAnchor = { left: 60, top: 120, width: 380, height: 18 };
    // Pointer inside default card span [60, 300 - inset]: stays aligned to anchor.left.
    expect(clampLinkCardPosition(wideAnchor, card, container, undefined, undefined, 140).left).toBe(60);
    // Pointer near the right end of a wide URL: shifts right so pointer sits inside the card.
    expect(clampLinkCardPosition(wideAnchor, card, container, undefined, undefined, 410).left).toBe(
      410 - card.width + TERMINAL_LINK_CARD_CURSOR_INSET_PX,
    );
    // Wrapped continuation row left of anchor.left: shifts left to cover pointerX.
    const wrappedAnchor = { left: 260, top: 120, width: 200, height: 18 };
    expect(clampLinkCardPosition(wrappedAnchor, card, container, undefined, undefined, 50).left).toBe(
      50 - TERMINAL_LINK_CARD_CURSOR_INSET_PX,
    );
  });

  it("clamps horizontally and vertically strictly inside the container", () => {
    const rightPos = clampLinkCardPosition({ left: 420, top: 120, width: 80, height: 18 }, card, container);
    expect(rightPos.left).toBe(500 - 240 - 8);

    const leftPos = clampLinkCardPosition({ left: -20, top: 120, width: 80, height: 18 }, card, container);
    expect(leftPos.left).toBe(8);

    const tinyContainer = { width: 200, height: 70 };
    const clamped = clampLinkCardPosition({ left: 10, top: 20, width: 80, height: 18 }, card, tinyContainer);
    expect(clamped.top).toBe(70 - 48 - 8);
    expect(clamped.placement).toBe("below");
  });
});

describe("dispatchTerminalLink and isTerminalLinkOpenDetail", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("validates event detail strictly for both URL and file variants", () => {
    expect(
      isTerminalLinkOpenDetail({ uri: "https://example.com", mode: "internal", server: "work", windowId: "@1" }),
    ).toBe(true);
    expect(
      isTerminalLinkOpenDetail({ kind: "url", uri: "https://example.com", mode: "external", server: "work", windowId: "@1" }),
    ).toBe(true);
    expect(
      isTerminalLinkOpenDetail({
        kind: "file",
        uri: "src/app.tsx:42:10",
        path: "src/app.tsx",
        line: 42,
        col: 10,
        server: "work",
        windowId: "@1",
      }),
    ).toBe(true);
    expect(isTerminalLinkOpenDetail({ kind: "file", uri: "x", path: "", server: "work", windowId: "@1" })).toBe(false);
    expect(
      isTerminalLinkOpenDetail({ kind: "file", uri: "x", path: "a.ts", line: 0, server: "work", windowId: "@1" }),
    ).toBe(false);
    expect(isTerminalLinkOpenDetail({ uri: "https://example.com", mode: "bogus", server: "work", windowId: "@1" })).toBe(
      false,
    );
    expect(isTerminalLinkOpenDetail(null)).toBe(false);
  });

  it("falls back to window.open for unhandled URL links but no-ops safely for unhandled file links", () => {
    const openSpy = vi.spyOn(window, "open").mockReturnValue(null);
    dispatchTerminalLink({ uri: "https://example.com", mode: "internal", server: "work", windowId: "@1" });
    expect(openSpy).toHaveBeenCalledWith("https://example.com", "_blank", "noopener,noreferrer");

    openSpy.mockClear();
    dispatchTerminalLink({
      kind: "file",
      uri: "src/app.tsx:42",
      path: "src/app.tsx",
      line: 42,
      server: "work",
      windowId: "@1",
    });
    expect(openSpy).not.toHaveBeenCalled();
  });

  it("suppresses fallback when a listener cancels the event", () => {
    const openSpy = vi.spyOn(window, "open").mockReturnValue(null);
    const seen: unknown[] = [];
    const listener = (e: Event) => {
      if (e instanceof CustomEvent && isTerminalLinkOpenDetail(e.detail)) {
        seen.push(e.detail);
        e.preventDefault();
      }
    };
    window.addEventListener(TERMINAL_LINK_EVENT, listener);
    try {
      dispatchTerminalLink({ uri: "https://example.com", mode: "internal", server: "work", windowId: "@1" });
    } finally {
      window.removeEventListener(TERMINAL_LINK_EVENT, listener);
    }
    expect(seen).toEqual([{ uri: "https://example.com", mode: "internal", server: "work", windowId: "@1" }]);
    expect(openSpy).not.toHaveBeenCalled();
  });

  it("extracts host label safely", () => {
    expect(terminalLinkHostLabel("https://github.com/sahil87/hexokit")).toBe("github.com");
    expect(terminalLinkHostLabel("http://localhost:5173/app")).toBe("localhost:5173");
    expect(terminalLinkHostLabel("not-a-url")).toBe("not-a-url");
  });
});
