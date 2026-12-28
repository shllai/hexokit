import { describe, it, expect, vi, afterEach } from "vitest";
import { render, screen, cleanup } from "@testing-library/react";
import { useTopBarMode } from "./use-top-bar-mode";

let mockMatches: Array<{ params: Record<string, string> }> = [];
let mockNotFound = false;

vi.mock("@tanstack/react-router", () => ({ useMatches: () => mockMatches }));
vi.mock("@/contexts/top-bar-slot-context", () => ({ useTopBarNotFound: () => mockNotFound }));

function Probe() {
  const { mode, serverParam, planId } = useTopBarMode();
  return <span data-testid="out">{JSON.stringify({ mode, serverParam, planId })}</span>;
}

function read(matches: Array<{ params: Record<string, string> }>, notFound = false) {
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

  it("forces host and withholds route params while the not-found page renders (retained fuzzy params must not win)", () => {
    const planOut = read([{ params: { id: "573761b6c268" } }], true);
    expect(planOut.mode).toBe("host");
    expect(planOut.planId).toBeUndefined();

    const boardOut = read([{ params: { server: "board" } }, { params: { server: "board", window: "x" } }], true);
    expect(boardOut.mode).toBe("host");
    expect(boardOut.serverParam).toBeUndefined();

    // Even before NotFoundPage's effect sets notFound=true, reserved "board" never drives server/terminal mode.
    const boardImmediateOut = read([{ params: { server: "board" } }, { params: { server: "board", window: "work" } }], false);
    expect(boardImmediateOut.mode).toBe("host");
    expect(boardImmediateOut.serverParam).toBeUndefined();
  });
});
