import { describe, expect, it } from "vitest";
import type { LayoutNode } from "@/types/grid";
import {
  MIN_TILE_H,
  MIN_TILE_W,
  ROOT_EDGE_PX,
  clampSplitWeightsDrag,
  collectGridStacks,
  collectGridSurfaces,
  computeGridGeometry,
  edgeBand,
  equalizeWeights,
  getAdjacentStackId,
  getAdjacentSurfaceId,
  reorderSurfaceInArray,
  resolveGridDropTarget,
} from "./grid-layout";

const sampleTree: LayoutNode = {
  type: "split",
  dir: "h",
  weights: [0.5, 0.5],
  children: [
    {
      type: "stack",
      id: "stk_1",
      active_surface_id: "sfc_1",
      surface_ids: ["sfc_1", "sfc_2"],
    },
    {
      type: "split",
      dir: "v",
      weights: [0.5, 0.5],
      children: [
        {
          type: "stack",
          id: "stk_2",
          active_surface_id: "sfc_3",
          surface_ids: ["sfc_3"],
        },
        {
          type: "stack",
          id: "stk_3",
          active_surface_id: "sfc_4",
          surface_ids: ["sfc_4"],
        },
      ],
    },
  ],
};

describe("grid-layout", () => {
  it("computes DFS stacks, surfaces, and sash geometry", () => {
    expect(collectGridStacks(sampleTree).map((s) => s.id)).toEqual(["stk_1", "stk_2", "stk_3"]);
    expect(collectGridSurfaces(sampleTree)).toEqual(["sfc_1", "sfc_2", "sfc_3", "sfc_4"]);

    const stage = { x: 0, y: 0, w: 1006, h: 606 };
    const geom = computeGridGeometry(sampleTree, stage, 6);
    expect(geom.stacks).toHaveLength(3);
    expect(geom.sashes).toHaveLength(2);

    // Root horizontal sash sits at x=500..506
    expect(geom.sashes[0].path).toEqual([]);
    expect(geom.sashes[0].dir).toBe("h");
    expect(geom.sashes[0].rect).toEqual({ x: 500, y: 0, w: 6, h: 606 });

    // Nested vertical sash sits inside right column at path [1]
    expect(geom.sashes[1].path).toEqual([1]);
    expect(geom.sashes[1].dir).toBe("v");
    expect(geom.sashes[1].rect).toEqual({ x: 506, y: 300, w: 500, h: 6 });
  });

  it("enforces edgeBand clamp(25%, 28px, 110px) and 18px root-span precedence", () => {
    expect(edgeBand(80)).toBe(28);
    expect(edgeBand(200)).toBe(50);
    expect(edgeBand(1000)).toBe(110);

    const stage = { x: 0, y: 0, w: 1006, h: 606 };
    const geom = computeGridGeometry(sampleTree, stage, 6);

    // Point within outer 18px of right edge wins as root-split over stk_2 right edge
    const rootHit = resolveGridDropTarget(
      stage,
      geom.stacks,
      { x: 1006 - (ROOT_EDGE_PX - 4), y: 120 },
      "sfc_1",
      "stk_1",
    );
    expect(rootHit?.kind).toBe("root-split");
    expect(rootHit?.side).toBe("right");
    expect(rootHit?.splitDir).toBe("h");
    expect(rootHit?.splitAfter).toBe(true);
    expect(rootHit?.splitRoot).toBe(true);
    expect(rootHit?.valid).toBe(true);

    // Point inside stk_2 left edge band -> split left on stk_2
    const edgeHit = resolveGridDropTarget(
      stage,
      geom.stacks,
      { x: 525, y: 150 },
      "sfc_1",
      "stk_1",
    );
    expect(edgeHit?.kind).toBe("split");
    expect(edgeHit?.targetStackId).toBe("stk_2");
    expect(edgeHit?.side).toBe("left");
    expect(edgeHit?.splitDir).toBe("h");
    expect(edgeHit?.splitAfter).toBe(false);
    expect(edgeHit?.valid).toBe(true);

    // Point in center of stk_2 -> stack merge
    const centerHit = resolveGridDropTarget(
      stage,
      geom.stacks,
      { x: 750, y: 150 },
      "sfc_1",
      "stk_1",
    );
    expect(centerHit?.kind).toBe("stack");
    expect(centerHit?.targetStackId).toBe("stk_2");
    expect(centerHit?.valid).toBe(true);
  });

  it("rejects splitting a 1-surface stack with itself and enforces 150x100 tile floor", () => {
    const soloTree: LayoutNode = {
      type: "stack",
      id: "stk_solo",
      active_surface_id: "sfc_solo",
      surface_ids: ["sfc_solo"],
    };
    const stage = { x: 0, y: 0, w: 800, h: 600 };
    const soloGeom = computeGridGeometry(soloTree, stage, 6);

    const selfEdge = resolveGridDropTarget(
      stage,
      soloGeom.stacks,
      { x: 770, y: 300 },
      "sfc_solo",
      "stk_solo",
    );
    expect(selfEdge?.valid).toBe(false);
    expect(selfEdge?.invalidReason).toContain("1-surface");

    const selfRoot = resolveGridDropTarget(
      stage,
      soloGeom.stacks,
      { x: 5, y: 300 },
      "sfc_solo",
      "stk_solo",
    );
    expect(selfRoot?.valid).toBe(false);

    // Tiny tile: 260x180 -> horizontal split produces < 150px wide tile -> rejected
    const tinyStage = { x: 0, y: 0, w: 260, h: 180 };
    const twoStackTree: LayoutNode = {
      type: "split",
      dir: "h",
      weights: [0.5, 0.5],
      children: [
        { type: "stack", id: "stk_a", active_surface_id: "sfc_a", surface_ids: ["sfc_a"] },
        { type: "stack", id: "stk_b", active_surface_id: "sfc_b", surface_ids: ["sfc_b"] },
      ],
    };
    const tinyGeom = computeGridGeometry(twoStackTree, tinyStage, 6);
    const tinyEdge = resolveGridDropTarget(
      tinyStage,
      tinyGeom.stacks,
      { x: 240, y: 90 },
      "sfc_a",
      "stk_a",
    );
    expect(tinyEdge?.kind).toBe("split");
    expect(tinyEdge?.valid).toBe(false);
    expect(tinyEdge?.invalidReason).toContain(`${MIN_TILE_W}×${MIN_TILE_H}`);
  });

  it("clamps split sash drag weights to the tile floor and equalizes weights", () => {
    const eq = equalizeWeights(3);
    expect(eq[0] + eq[1] + eq[2]).toBeCloseTo(1, 6);

    const dragged = clampSplitWeightsDrag([0.5, 0.5], 0, -480, 1000, "h");
    expect(dragged[0] * 1000).toBeGreaterThanOrEqual(MIN_TILE_W - 0.01);
    expect(dragged[0] + dragged[1]).toBeCloseTo(1, 6);
  });

  it("navigates adjacent stacks, surfaces, and reorders surfaces in a stack", () => {
    expect(getAdjacentStackId(sampleTree, "stk_1", 1)).toBe("stk_2");
    expect(getAdjacentStackId(sampleTree, "stk_1", -1)).toBe("stk_3");
    const stk1 = collectGridStacks(sampleTree)[0];
    expect(getAdjacentSurfaceId(stk1, 1)).toBe("sfc_2");
    expect(reorderSurfaceInArray(["sfc_1", "sfc_2", "sfc_3"], "sfc_2", 1)).toEqual([
      "sfc_1",
      "sfc_3",
      "sfc_2",
    ]);
    expect(reorderSurfaceInArray(["sfc_1", "sfc_2"], "sfc_1", -1)).toBeNull();
  });
});
