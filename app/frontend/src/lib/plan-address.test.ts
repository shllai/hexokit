import { describe, expect, it } from "vitest";
import { formatPlanTabLabel, isGridPlanTab, resolvePlanTabNavigation } from "./plan-address";
import { validateAppLayoutSearch } from "./settings-address";

describe("?plan=queue", () => {
  it("survives the app-layout search, beside settings", () => {
    expect(validateAppLayoutSearch({ plan: "queue", tab: "@1" })).toEqual({ plan: "queue" });
    expect(validateAppLayoutSearch({ plan: "queue", settings: "hosts" })).toEqual({
      plan: "queue",
      settings: "hosts",
    });
    expect(validateAppLayoutSearch({ plan: "other" })).toEqual({});
  });
});

describe("resolvePlanTabNavigation", () => {
  it("routes Grid tabs with tab_id and surface_id to /workspace/$workspace/$tab#sfc_id", () => {
    expect(
      resolvePlanTabNavigation({
        server: "hexokit",
        workspace: "hexokit",
        window_id: "tab_01JXYZ00000000000000000001",
        tab_id: "tab_01JXYZ00000000000000000001",
        surface_id: "sfc_01JXYZ00000000000000000002",
        name: "SHL-128",
      }),
    ).toEqual({
      to: "/workspace/$workspace/$tab",
      params: {
        workspace: "hexokit",
        tab: "tab_01JXYZ00000000000000000001",
      },
      hash: "sfc_01JXYZ00000000000000000002",
      search: {},
    });
  });

  it("detects Grid tabs by tab_ prefix even when tab_id/workspace are omitted", () => {
    expect(
      isGridPlanTab({
        server: "ws.grid",
        window_id: "tab_01JXYZ00000000000000000001",
      }),
    ).toBe(true);
    expect(
      resolvePlanTabNavigation({
        server: "ws.grid",
        window_id: "tab_01JXYZ00000000000000000001",
      }),
    ).toEqual({
      to: "/workspace/$workspace/$tab",
      params: {
        workspace: "ws.grid",
        tab: "tab_01JXYZ00000000000000000001",
      },
      search: {},
    });
  });

  it("falls back to /workspace/$workspace when no Grid tab_id is present", () => {
    expect(
      isGridPlanTab({
        server: "work",
        window_id: "@8",
      }),
    ).toBe(false);
    expect(
      resolvePlanTabNavigation({
        server: "work",
        window_id: "@8",
      }),
    ).toEqual({
      to: "/workspace/$workspace",
      params: { workspace: "work" },
      search: {},
    });
  });
});

describe("formatPlanTabLabel", () => {
  it("formats readable labels for Grid tabs and preserves window_id for tmux tabs", () => {
    expect(
      formatPlanTabLabel({
        server: "hexokit",
        window_id: "tab_01JXYZ00000000000000000001",
        tab_id: "tab_01JXYZ00000000000000000001",
        name: "SHL-128",
      }),
    ).toBe("SHL-128");
    expect(
      formatPlanTabLabel({
        server: "hexokit",
        window_id: "tab_01JXYZ00000000000000000001",
      }),
    ).toBe("tab_01JXYZ…");
    expect(
      formatPlanTabLabel({
        server: "work",
        window_id: "@8",
      }),
    ).toBe("@8");
  });
});
