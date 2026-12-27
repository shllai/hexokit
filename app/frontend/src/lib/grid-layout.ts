import type {
  LayoutNode,
  LayoutSplitNode,
  LayoutStackNode,
  SplitDir,
  SurfaceKind,
  Tab,
} from "@/types/grid";
import {
  EDGE_BAND_FRACTION,
  EDGE_BAND_MAX_PX,
  EDGE_BAND_MIN_PX,
  MIN_TILE_H,
  MIN_TILE_W,
  ROOT_EDGE_PX,
  edgeBand,
  rootZoneAt,
  zoneAt,
} from "./layout-drop";

export {
  EDGE_BAND_FRACTION,
  EDGE_BAND_MAX_PX,
  EDGE_BAND_MIN_PX,
  MIN_TILE_H,
  MIN_TILE_W,
  ROOT_EDGE_PX,
  edgeBand,
};

export const GRID_SPLIT_GAP_PX = 6;

export interface GridRect {
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface GridPoint {
  x: number;
  y: number;
}

export type GridDropSide = "left" | "right" | "top" | "bottom";

export interface GridStackGeom {
  stack: LayoutStackNode;
  rect: GridRect;
}

export interface GridSashGeom {
  path: number[];
  dir: SplitDir;
  weights: number[];
  index: number;
  rect: GridRect;
  containerSize: number;
}

export interface GridGeometry {
  stacks: GridStackGeom[];
  sashes: GridSashGeom[];
}

export interface GridDropTarget {
  kind: "root-split" | "split" | "stack";
  side?: GridDropSide;
  splitDir?: SplitDir;
  splitAfter?: boolean;
  splitRoot?: boolean;
  targetStackId?: string;
  previewRect: GridRect;
  label: string;
  valid: boolean;
  invalidReason?: string;
}

export function collectGridStacks(node: LayoutNode | null | undefined): LayoutStackNode[] {
  if (!node) return [];
  if (node.type === "stack") return [node];
  const out: LayoutStackNode[] = [];
  for (const child of node.children) {
    out.push(...collectGridStacks(child));
  }
  return out;
}

export function collectGridSurfaces(node: LayoutNode | null | undefined): string[] {
  const out: string[] = [];
  for (const st of collectGridStacks(node)) {
    out.push(...st.surface_ids);
  }
  return out;
}

export function findGridStack(
  node: LayoutNode | null | undefined,
  stackId: string | null | undefined,
): LayoutStackNode | null {
  if (!node || !stackId) return null;
  for (const st of collectGridStacks(node)) {
    if (st.id === stackId) return st;
  }
  return null;
}

export function findStackForSurface(
  node: LayoutNode | null | undefined,
  surfaceId: string | null | undefined,
): LayoutStackNode | null {
  if (!node || !surfaceId) return null;
  for (const st of collectGridStacks(node)) {
    if (st.surface_ids.includes(surfaceId)) return st;
  }
  return null;
}

export function resolveFocusedStackId(tab: Tab | null | undefined): string | null {
  if (!tab || !tab.layout) return null;
  if (tab.focused_stack_id && findGridStack(tab.layout, tab.focused_stack_id)) {
    return tab.focused_stack_id;
  }
  const stacks = collectGridStacks(tab.layout);
  return stacks[0]?.id ?? null;
}

export function computeGridGeometry(
  node: LayoutNode | null | undefined,
  rect: GridRect,
  splitGapPx: number = GRID_SPLIT_GAP_PX,
): GridGeometry {
  const stacks: GridStackGeom[] = [];
  const sashes: GridSashGeom[] = [];
  if (!node) return { stacks, sashes };

  function walk(cur: LayoutNode, box: GridRect, path: number[]): void {
    if (cur.type === "stack") {
      stacks.push({ stack: cur, rect: box });
      return;
    }

    const n = cur.children.length;
    if (n === 0) return;

    const totalGap = Math.max(0, n - 1) * splitGapPx;
    const isH = cur.dir === "h";
    const axisSize = Math.max(0, (isH ? box.w : box.h) - totalGap);
    const weights = normalizeGridWeights(cur.weights, n);

    let cursor = isH ? box.x : box.y;
    for (let i = 0; i < n; i++) {
      const childSpan = axisSize * weights[i];
      const childBox: GridRect = isH
        ? { x: cursor, y: box.y, w: childSpan, h: box.h }
        : { x: box.x, y: cursor, w: box.w, h: childSpan };
      walk(cur.children[i], childBox, [...path, i]);

      cursor += childSpan;
      if (i < n - 1) {
        const sashRect: GridRect = isH
          ? { x: cursor, y: box.y, w: splitGapPx, h: box.h }
          : { x: box.x, y: cursor, w: box.w, h: splitGapPx };
        sashes.push({
          path,
          dir: cur.dir,
          weights,
          index: i,
          rect: sashRect,
          containerSize: axisSize,
        });
        cursor += splitGapPx;
      }
    }
  }

  walk(node, rect, []);
  return { stacks, sashes };
}

export function normalizeGridWeights(weights: number[], count: number): number[] {
  if (count <= 0) return [];
  if (weights.length !== count) {
    const eq = 1 / count;
    return new Array(count).fill(eq);
  }
  let sum = 0;
  for (const w of weights) {
    if (!Number.isFinite(w) || w <= 0) {
      const eq = 1 / count;
      return new Array(count).fill(eq);
    }
    sum += w;
  }
  const out = weights.map((w) => w / sum);
  return out;
}

export function equalizeWeights(count: number): number[] {
  if (count <= 1) return [1];
  const eq = 1 / count;
  const out = new Array<number>(count).fill(eq);
  let sum = 0;
  for (let i = 0; i < count - 1; i++) sum += out[i];
  out[count - 1] = 1 - sum;
  return out;
}

export function clampSplitWeightsDrag(
  weights: number[],
  sashIndex: number,
  deltaPx: number,
  containerSizePx: number,
  dir: SplitDir,
): number[] {
  const n = weights.length;
  if (n < 2 || sashIndex < 0 || sashIndex >= n - 1 || containerSizePx <= 0) {
    return weights;
  }
  const norm = normalizeGridWeights(weights, n);
  const pairWeight = norm[sashIndex] + norm[sashIndex + 1];
  const minPx = dir === "h" ? MIN_TILE_W : MIN_TILE_H;
  const minWeight = Math.min(pairWeight * 0.48, minPx / containerSizePx);
  const deltaW = deltaPx / containerSizePx;

  let leftW = norm[sashIndex] + deltaW;
  let rightW = pairWeight - leftW;

  if (leftW < minWeight) {
    leftW = minWeight;
    rightW = pairWeight - leftW;
  } else if (rightW < minWeight) {
    rightW = minWeight;
    leftW = pairWeight - rightW;
  }

  const next = [...norm];
  next[sashIndex] = leftW;
  next[sashIndex + 1] = rightW;
  return normalizeGridWeights(next, n);
}

function sideToSplit(side: GridDropSide): { splitDir: SplitDir; splitAfter: boolean } {
  switch (side) {
    case "left":
      return { splitDir: "h", splitAfter: false };
    case "right":
      return { splitDir: "h", splitAfter: true };
    case "top":
      return { splitDir: "v", splitAfter: false };
    case "bottom":
      return { splitDir: "v", splitAfter: true };
  }
}

function halfPreviewRect(rect: GridRect, side: GridDropSide): GridRect {
  switch (side) {
    case "left":
      return { x: rect.x, y: rect.y, w: rect.w / 2, h: rect.h };
    case "right":
      return { x: rect.x + rect.w / 2, y: rect.y, w: rect.w / 2, h: rect.h };
    case "top":
      return { x: rect.x, y: rect.y, w: rect.w, h: rect.h / 2 };
    case "bottom":
      return { x: rect.x, y: rect.y + rect.h / 2, w: rect.w, h: rect.h / 2 };
  }
}

function splitMeetsTileFloor(rect: GridRect, splitDir: SplitDir, gapPx: number): boolean {
  if (splitDir === "h") {
    const childW = (rect.w - gapPx) / 2;
    return childW >= MIN_TILE_W && rect.h >= MIN_TILE_H;
  }
  const childH = (rect.h - gapPx) / 2;
  return rect.w >= MIN_TILE_W && childH >= MIN_TILE_H;
}

export function resolveGridDropTarget(
  stageRect: GridRect,
  stackGeoms: GridStackGeom[],
  point: GridPoint,
  sourceSurfaceId: string,
  sourceStackId: string,
  splitGapPx: number = GRID_SPLIT_GAP_PX,
): GridDropTarget | null {
  if (
    point.x < stageRect.x ||
    point.x > stageRect.x + stageRect.w ||
    point.y < stageRect.y ||
    point.y > stageRect.y + stageRect.h
  ) {
    return null;
  }

  // 1. Root outer 18px span band (highest precedence).
  const rootSide = rootZoneAt(stageRect, point);
  if (rootSide !== null) {
    const { splitDir, splitAfter } = sideToSplit(rootSide);
    const previewRect = halfPreviewRect(stageRect, rootSide);
    const isSoloSelf =
      stackGeoms.length === 1 &&
      stackGeoms[0].stack.id === sourceStackId &&
      stackGeoms[0].stack.surface_ids.length <= 1;
    if (isSoloSelf) {
      return {
        kind: "root-split",
        side: rootSide,
        splitDir,
        splitAfter,
        splitRoot: true,
        previewRect,
        label: `Cannot split sole stack (${sourceSurfaceId})`,
        valid: false,
        invalidReason: "Cannot split a 1-surface stack with itself",
      };
    }
    const floorOk = splitMeetsTileFloor(stageRect, splitDir, splitGapPx);
    return {
      kind: "root-split",
      side: rootSide,
      splitDir,
      splitAfter,
      splitRoot: true,
      previewRect,
      label: floorOk
        ? `Span ${rootSide} (root split)`
        : `Tile too small (< ${MIN_TILE_W}×${MIN_TILE_H}px)`,
      valid: floorOk,
      invalidReason: floorOk ? undefined : `Minimum tile size is ${MIN_TILE_W}×${MIN_TILE_H}px`,
    };
  }

  // 2. Per-stack edge split or center stack merge.
  for (const geom of stackGeoms) {
    const r = geom.rect;
    if (point.x < r.x || point.x > r.x + r.w || point.y < r.y || point.y > r.y + r.h) {
      continue;
    }

    const zone = zoneAt(r, point);
    const isSameStack = geom.stack.id === sourceStackId;
    const isSoloSelf = isSameStack && geom.stack.surface_ids.length <= 1;

    if (zone === "center") {
      if (isSameStack) {
        return null;
      }
      return {
        kind: "stack",
        targetStackId: geom.stack.id,
        previewRect: r,
        label: "Stack into target",
        valid: true,
      };
    }

    const { splitDir, splitAfter } = sideToSplit(zone);
    const previewRect = halfPreviewRect(r, zone);
    if (isSoloSelf) {
      return {
        kind: "split",
        side: zone,
        splitDir,
        splitAfter,
        splitRoot: false,
        targetStackId: geom.stack.id,
        previewRect,
        label: "Cannot split 1-surface stack with itself",
        valid: false,
        invalidReason: "Cannot split a 1-surface stack with itself",
      };
    }

    const floorOk = splitMeetsTileFloor(r, splitDir, splitGapPx);
    return {
      kind: "split",
      side: zone,
      splitDir,
      splitAfter,
      splitRoot: false,
      targetStackId: geom.stack.id,
      previewRect,
      label: floorOk
        ? `Split ${zone} → new stack`
        : `Tile too small (< ${MIN_TILE_W}×${MIN_TILE_H}px)`,
      valid: floorOk,
      invalidReason: floorOk ? undefined : `Minimum tile size is ${MIN_TILE_W}×${MIN_TILE_H}px`,
    };
  }

  return null;
}

export function getAdjacentStackId(
  layout: LayoutNode | null | undefined,
  currentStackId: string | null | undefined,
  delta: -1 | 1,
): string | null {
  const stacks = collectGridStacks(layout);
  if (stacks.length === 0) return null;
  if (stacks.length === 1) return stacks[0].id;
  const idx = stacks.findIndex((s) => s.id === currentStackId);
  if (idx < 0) return stacks[0].id;
  const nextIdx = (idx + delta + stacks.length) % stacks.length;
  return stacks[nextIdx].id;
}

export function getAdjacentSurfaceId(
  stack: LayoutStackNode | null | undefined,
  delta: -1 | 1,
): string | null {
  if (!stack || stack.surface_ids.length === 0) return null;
  if (stack.surface_ids.length === 1) return stack.surface_ids[0];
  const idx = stack.surface_ids.indexOf(stack.active_surface_id);
  const start = idx < 0 ? 0 : idx;
  const nextIdx = (start + delta + stack.surface_ids.length) % stack.surface_ids.length;
  return stack.surface_ids[nextIdx];
}

export function reorderSurfaceInArray(
  surfaceIds: string[],
  surfaceId: string,
  delta: -1 | 1,
): string[] | null {
  const idx = surfaceIds.indexOf(surfaceId);
  if (idx < 0) return null;
  const nextIdx = idx + delta;
  if (nextIdx < 0 || nextIdx >= surfaceIds.length) return null;
  const copy = [...surfaceIds];
  const [item] = copy.splice(idx, 1);
  copy.splice(nextIdx, 0, item);
  return copy;
}

export function findSplitNodeAtPath(
  root: LayoutNode | null | undefined,
  path: number[],
): LayoutSplitNode | null {
  let cur: LayoutNode | null | undefined = root;
  for (const step of path) {
    if (!cur || cur.type !== "split") return null;
    cur = cur.children[step];
  }
  return cur && cur.type === "split" ? cur : null;
}

export interface SurfaceKindMeta {
  glyph: string;
  label: string;
  shortLabel: string;
}

export function surfaceKindMeta(kind: SurfaceKind): SurfaceKindMeta {
  switch (kind) {
    case "terminal":
      return { glyph: ">_", label: "Terminal", shortLabel: "TTY" };
    case "webview":
      return { glyph: "◎", label: "Webview", shortLabel: "Web" };
    case "vscode":
      return { glyph: "{}", label: "VS Code", shortLabel: "Code" };
    case "gui":
      return { glyph: "▣", label: "GUI", shortLabel: "GUI" };
  }
}
