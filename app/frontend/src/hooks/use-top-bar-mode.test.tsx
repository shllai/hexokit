import { describe, it, expect, vi, afterEach } from "vitest";
import { render, screen, cleanup } from "@testing-library/react";
import { useTopBarMode } from "./use-top-bar-mode";

type MockMatch = {
  params: Record<string, string>;
  pathname?: string;
  routeId?: string;
};

let mockMatches: MockMatch[] = [];
let mockNotFound = false;

vi.mock("@tanstack/react-router", () => ({ useMatches: () => mockMatches }));
vi.mock("@/contexts/top-bar-slot-context", () => ({ useTopBarNotFound: () => mockNotFound }));

function Probe() {
  const { mode, serverParam, planId, workspaceParam, tabParam } = useTopBarMode();
  return (
    <span data-testid="out">
      {JSON.stringify({ mode, serverParam, planId, workspaceParam, tabParam })}
    </span>
  );
}

function read(matches: MockMatch[], notFound = false) {
  mockMatches = matches;
  mockNotFound = notFound;
  render(<Probe />);
  const out = JSON.parse(screen.getByTestId("out").textContent ?? "{}");
  cleanup();
  return out;
}

afterEach(cleanup);

describe("useTopBarMode", () => {
  it("derives the mode from the deepest-first param walk", () => {
    expect(read([{ params: {} }]).mode).toBe("host");
    expect(read([{ params: { server: "a" } }])).toMatchObject({ mode: "server", serverParam: "a" });
    expect(read([{ params: { server: "a" } }, { params: { server: "a", window: "@1" } }]).mode).toBe("terminal");
    expect(read([{ params: { id: "573761b6c268" } }])).toMatchObject({
      mode: "plan",
      planId: "573761b6c268",
    });
  });

  it("derives workspace mode and populates serverParam for /workspace routes", () => {
    expect(
      read([{ params: {}, pathname: "/workspace", routeId: "/_appLayout/workspace" }]),
    ).toEqual({
      mode: "workspace",
    });

    expect(
      read([
        {
          params: { workspace: "alpha" },
          pathname: "/workspace/alpha",
          routeId: "/_appLayout/workspace/$workspace",
        },
      ]),
    ).toEqual({
      mode: "workspace",
      serverParam: "alpha",
      workspaceParam: "alpha",
    });

    expect(
      read([
        {
          params: { workspace: "alpha", tab: "tab_1" },
          pathname: "/workspace/alpha/tab_1",
          routeId: "/_appLayout/workspace/$workspace/$tab",
        },
      ]),
    ).toEqual({
      mode: "workspace",
      serverParam: "alpha",
      workspaceParam: "alpha",
      tabParam: "tab_1",
    });
  });

  it("forces host and withholds route params while the not-found page renders (retained fuzzy params must not win)", () => {
    const planOut = read([{ params: { id: "573761b6c268" } }], true);
    expect(planOut.mode).toBe("host");
    expect(planOut.planId).toBeUndefined();

    const workspaceOut = read(
      [
        {
          params: { workspace: "alpha", tab: "tab_1" },
          pathname: "/workspace/alpha/tab_1",
        },
      ],
      true,
    );
    expect(workspaceOut.mode).toBe("host");
    expect(workspaceOut.serverParam).toBeUndefined();
    expect(workspaceOut.workspaceParam).toBeUndefined();
    expect(workspaceOut.tabParam).toBeUndefined();

    const boardOut = read([{ params: { server: "board" } }, { params: { server: "board", window: "x" } }], true);
    expect(boardOut.mode).toBe("host");
    expect(boardOut.serverParam).toBeUndefined();

    // Even before NotFoundPage's effect sets notFound=true, reserved "board" never drives server/terminal mode.
    const boardImmediateOut = read([{ params: { server: "board" } }, { params: { server: "board", window: "work" } }], false);
    expect(boardImmediateOut.mode).toBe("host");
    expect(boardImmediateOut.serverParam).toBeUndefined();
  });
});
