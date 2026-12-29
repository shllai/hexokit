import { describe, it, expect, vi } from "vitest";
import { buildNavActions } from "./nav";

const noop = {
  onBack: () => {},
  onForward: () => {},
  onWorkspaces: () => {},
  onHost: () => {},
};

describe("buildNavActions (Go: palette parity)", () => {
  it("always offers Back and Forward first (history is global)", () => {
    const actions = buildNavActions("workspace", "alpha", noop);
    expect(actions.slice(0, 2).map((a) => a.id)).toEqual(["go-back", "go-forward"]);
    expect(actions[0].label).toBe("Go: Back");
    expect(actions[1].label).toBe("Go: Forward");
  });

  it("emits Go: Host as the final entry on every supported mode", () => {
    for (const mode of ["host", "workspace", "plan"] as const) {
      const ids = buildNavActions(mode, "alpha", noop).map((a) => a.id);
      expect(ids[ids.length - 1]).toBe("go-host");
    }
  });

  it("offers Go: Workspaces on host and plan modes, and omits it on workspace mode", () => {
    expect(buildNavActions("host", "", noop).map((a) => a.id)).toEqual([
      "go-back",
      "go-forward",
      "go-workspaces",
      "go-host",
    ]);
    expect(buildNavActions("plan", "", noop).map((a) => a.id)).toEqual([
      "go-back",
      "go-forward",
      "go-workspaces",
      "go-host",
    ]);
    expect(buildNavActions("workspace", "alpha", noop).map((a) => a.id)).toEqual([
      "go-back",
      "go-forward",
      "go-host",
    ]);
  });

  it("wires each action's onSelect to its own handler", () => {
    const handlers = {
      onBack: vi.fn(),
      onForward: vi.fn(),
      onWorkspaces: vi.fn(),
      onHost: vi.fn(),
    };
    const actions = buildNavActions("host", "", handlers);
    const byId = (id: string) => actions.find((a) => a.id === id)!;
    byId("go-back").onSelect();
    byId("go-forward").onSelect();
    byId("go-workspaces").onSelect();
    byId("go-host").onSelect();
    expect(handlers.onBack).toHaveBeenCalledTimes(1);
    expect(handlers.onForward).toHaveBeenCalledTimes(1);
    expect(handlers.onWorkspaces).toHaveBeenCalledTimes(1);
    expect(handlers.onHost).toHaveBeenCalledTimes(1);
  });
});
