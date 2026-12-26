import type { PlanBucket, PlanIssue, PlanProjectPolicy } from "@/api/client";
import { normalizeBucket } from "./plan-buckets";

export const NODE_WIDTH = 196;
export const NODE_HEIGHT = 96;
export const WAVE_GAP_X = 236;
export const ROW_GAP_Y = 22;
export const CANVAS_PAD_X = 28;
export const CANVAS_PAD_Y = 44;
export const CONTAINER_HDR_H = 68;
export const CONTAINER_PAD_X = 14;
export const CONTAINER_PAD_BOTTOM = 14;

export type DagEdgeStatus = "satisfied" | "stacked" | "canceled" | "pending";

export interface DagNodeLayout {
  issue: PlanIssue;
  bucket: PlanBucket;
  wave: number;
  x: number;
  y: number;
  width: number;
  height: number;
  parentKey?: string;
}

export interface DagContainerLayout {
  issue: PlanIssue;
  bucket: PlanBucket;
  minWave: number;
  maxWave: number;
  x: number;
  y: number;
  width: number;
  height: number;
  childKeys: string[];
  doneCount: number;
  totalCount: number;
}

export interface DagEdgeLayout {
  id: string;
  fromKey: string;
  toKey: string;
  status: DagEdgeStatus;
  d: string;
}

export interface DagWaveColumn {
  wave: number;
  x: number;
  nodeKeys: string[];
}

export interface DagLayoutResult {
  nodes: DagNodeLayout[];
  containers: DagContainerLayout[];
  edges: DagEdgeLayout[];
  waves: DagWaveColumn[];
  width: number;
  height: number;
}

export interface ComputeDagLayoutOptions {
  /** When false, hides non-blocking CANCELED issues and canceled-only CONTAINER frames. Defaults to true. */
  showCanceled?: boolean;
}

function isOpenNonTerminal(issue: PlanIssue): boolean {
  const bucket = normalizeBucket(issue);
  if (bucket === "DONE" || bucket === "CANCELED") return false;
  return (
    issue.canonical_state !== "Done" &&
    issue.canonical_state !== "Canceled" &&
    issue.canonical_state !== "Duplicate"
  );
}

/**
 * Filter plan issues for display when CANCELED issues are hidden.
 * Retains any CANCELED issue blocking an open non-terminal issue (fail-closed
 * `canceled_edge`) and prunes CONTAINER parents whose only children in the
 * graph are hidden canceled issues.
 */
export function filterVisiblePlanIssues(
  issues: readonly PlanIssue[],
  showCanceled: boolean,
): PlanIssue[] {
  if (showCanceled || issues.length === 0) {
    return [...issues];
  }

  const byKey = new Map<string, PlanIssue>();
  for (const issue of issues) {
    byKey.set(issue.identifier, issue);
  }

  const retainedCanceledKeys = new Set<string>();
  for (const issue of issues) {
    if (!isOpenNonTerminal(issue)) continue;
    for (const blockerKey of issue.blocked_by ?? []) {
      const blocker = byKey.get(blockerKey);
      if (blocker && normalizeBucket(blocker) === "CANCELED") {
        retainedCanceledKeys.add(blockerKey);
      }
    }
    for (const blockerKey of issue.canceled_blockers ?? []) {
      const blocker = byKey.get(blockerKey);
      if (blocker && normalizeBucket(blocker) === "CANCELED") {
        retainedCanceledKeys.add(blockerKey);
      }
    }
  }

  const hiddenKeys = new Set<string>();
  for (const issue of issues) {
    if (normalizeBucket(issue) === "CANCELED" && !retainedCanceledKeys.has(issue.identifier)) {
      hiddenKeys.add(issue.identifier);
    }
  }

  const rawChildrenByParent = new Map<string, PlanIssue[]>();
  for (const issue of issues) {
    if (issue.parent_key && byKey.has(issue.parent_key) && issue.parent_key !== issue.identifier) {
      const list = rawChildrenByParent.get(issue.parent_key) ?? [];
      list.push(issue);
      rawChildrenByParent.set(issue.parent_key, list);
    }
  }

  let changed = true;
  while (changed) {
    changed = false;
    for (const [parentKey, children] of rawChildrenByParent.entries()) {
      if (hiddenKeys.has(parentKey)) continue;
      if (children.length > 0 && children.every((child) => hiddenKeys.has(child.identifier))) {
        hiddenKeys.add(parentKey);
        changed = true;
      }
    }
  }

  return issues.filter((issue) => !hiddenKeys.has(issue.identifier));
}

type Interval = [number, number];

function effectiveRepo(issue: PlanIssue, policy?: PlanProjectPolicy): string {
  return (issue.repo || policy?.default_repo || "").trim().toLowerCase();
}

/** Mirrors Go's `linear.blockerSatisfied` semantics for edge styling. */
export function classifyBlockerEdge(
  blocker: PlanIssue,
  dependent: PlanIssue,
  policy?: PlanProjectPolicy,
): DagEdgeStatus {
  if (blocker.canonical_state === "Canceled" || blocker.canonical_state === "Duplicate") {
    return "canceled";
  }
  if (blocker.canonical_state === "Done") {
    return "satisfied";
  }
  if (
    blocker.canonical_state === "In Review" &&
    blocker.kind === "build" &&
    dependent.kind === "build"
  ) {
    const br = effectiveRepo(blocker, policy);
    const dr = effectiveRepo(dependent, policy);
    const mode = (dependent.mode || policy?.merge_mode || "cherry-pick-ladder").toLowerCase();
    if (br && dr && br === dr && (mode === "stacked-prs" || mode === "cherry-pick-ladder")) {
      return "stacked";
    }
  }
  return "pending";
}

function findFreeY(
  occupiedByWave: Map<number, Interval[]>,
  startWave: number,
  endWave: number,
  height: number,
): number {
  let y = CANVAS_PAD_Y;
  const intervals: Interval[] = [];
  for (let w = startWave; w <= endWave; w++) {
    const list = occupiedByWave.get(w);
    if (list) intervals.push(...list);
  }
  intervals.sort((a, b) => a[0] - b[0]);
  for (const [oy1, oy2] of intervals) {
    if (y + height + ROW_GAP_Y <= oy1) break;
    if (y < oy2 + ROW_GAP_Y) {
      y = oy2 + ROW_GAP_Y;
    }
  }
  return y;
}

function occupyY(
  occupiedByWave: Map<number, Interval[]>,
  startWave: number,
  endWave: number,
  y1: number,
  y2: number,
): void {
  for (let w = startWave; w <= endWave; w++) {
    const list = occupiedByWave.get(w) ?? [];
    list.push([y1, y2]);
    occupiedByWave.set(w, list);
  }
}

function compareIdentifiers(a: string, b: string): number {
  return a.localeCompare(b, undefined, { numeric: true });
}

function buildEdgePath(from: DagNodeLayout, to: DagNodeLayout): string {
  const x1 = from.x + from.width;
  const y1 = from.y + from.height / 2;
  const x2 = to.x - 2;
  const y2 = to.y + to.height / 2;
  if (x2 >= x1) {
    const dx = Math.max(24, (x2 - x1) * 0.44);
    return `M ${x1} ${y1} C ${x1 + dx} ${y1}, ${x2 - dx} ${y2}, ${x2} ${y2}`;
  }
  // Cycle back-edge: loop cleanly above/below so arrowheads remain legible.
  const loopOffset = 48;
  const ctrlY = Math.min(y1, y2) - loopOffset;
  return `M ${x1} ${y1} C ${x1 + 36} ${ctrlY}, ${x2 - 36} ${ctrlY}, ${x2} ${y2}`;
}

/**
 * Deterministic left-to-right topological wave layout with parent CONTAINER
 * bounding frames and cycle-safe longest-path wave assignment.
 */
export function computeDagLayout(
  issues: readonly PlanIssue[],
  policy?: PlanProjectPolicy,
  options?: ComputeDagLayoutOptions,
): DagLayoutResult {
  const visibleIssues = filterVisiblePlanIssues(issues, options?.showCanceled ?? true);
  if (visibleIssues.length === 0) {
    return { nodes: [], containers: [], edges: [], waves: [], width: 0, height: 0 };
  }

  const byKey = new Map<string, PlanIssue>();
  for (const issue of visibleIssues) {
    byKey.set(issue.identifier, issue);
  }

  const childrenByParent = new Map<string, PlanIssue[]>();
  for (const issue of visibleIssues) {
    if (issue.parent_key && byKey.has(issue.parent_key) && issue.parent_key !== issue.identifier) {
      const list = childrenByParent.get(issue.parent_key) ?? [];
      list.push(issue);
      childrenByParent.set(issue.parent_key, list);
    }
  }

  const containerKeys = new Set<string>();
  for (const issue of visibleIssues) {
    const bucket = normalizeBucket(issue);
    if (
      bucket === "CONTAINER" ||
      issue.has_sub_issues ||
      (childrenByParent.get(issue.identifier)?.length ?? 0) > 0
    ) {
      containerKeys.add(issue.identifier);
    }
  }

  const waveMemo = new Map<string, number>();
  const visiting = new Set<string>();

  const computeWave = (key: string): number => {
    const cached = waveMemo.get(key);
    if (cached !== undefined) return cached;
    if (visiting.has(key)) return 0; // Break cycle safely.
    const issue = byKey.get(key);
    if (!issue) return 0;
    visiting.add(key);
    let maxParentWave = -1;
    for (const blockerKey of issue.blocked_by ?? []) {
      if (blockerKey === key || !byKey.has(blockerKey)) continue;
      if (visiting.has(blockerKey)) continue;
      const w = computeWave(blockerKey);
      if (w > maxParentWave) maxParentWave = w;
    }
    visiting.delete(key);
    const wave = maxParentWave + 1;
    waveMemo.set(key, wave);
    return wave;
  };

  for (const issue of visibleIssues) {
    computeWave(issue.identifier);
  }

  const occupiedByWave = new Map<number, Interval[]>();
  const containers: DagContainerLayout[] = [];
  const nodes: DagNodeLayout[] = [];
  const nodeByKey = new Map<string, DagNodeLayout>();

  // 1. Place parent CONTAINER frames and their enclosed sub-issues first so
  //    every sub-issue sits strictly inside its parent frame without overlap.
  const sortedContainers = visibleIssues
    .filter((i) => containerKeys.has(i.identifier))
    .sort((a, b) => {
      const aKids = childrenByParent.get(a.identifier) ?? [];
      const bKids = childrenByParent.get(b.identifier) ?? [];
      const aMin = aKids.length > 0 ? Math.min(...aKids.map((k) => waveMemo.get(k.identifier) ?? 0)) : waveMemo.get(a.identifier) ?? 0;
      const bMin = bKids.length > 0 ? Math.min(...bKids.map((k) => waveMemo.get(k.identifier) ?? 0)) : waveMemo.get(b.identifier) ?? 0;
      return aMin - bMin || compareIdentifiers(a.identifier, b.identifier);
    });

  for (const parent of sortedContainers) {
    const kids = (childrenByParent.get(parent.identifier) ?? []).filter(
      (k) => !containerKeys.has(k.identifier),
    );
    if (kids.length === 0) {
      const w = waveMemo.get(parent.identifier) ?? 0;
      const frameW = NODE_WIDTH + CONTAINER_PAD_X * 2;
      const frameH = CONTAINER_HDR_H + 28;
      const y = findFreeY(occupiedByWave, w, w, frameH);
      const x = CANVAS_PAD_X + w * WAVE_GAP_X - CONTAINER_PAD_X;
      occupyY(occupiedByWave, w, w, y, y + frameH);
      containers.push({
        issue: parent,
        bucket: normalizeBucket(parent),
        minWave: w,
        maxWave: w,
        x,
        y,
        width: frameW,
        height: frameH,
        childKeys: [],
        doneCount: 0,
        totalCount: 0,
      });
      continue;
    }

    const kidsByWave = new Map<number, PlanIssue[]>();
    let minWave = Infinity;
    let maxWave = -Infinity;
    for (const kid of kids) {
      const w = waveMemo.get(kid.identifier) ?? 0;
      if (w < minWave) minWave = w;
      if (w > maxWave) maxWave = w;
      const arr = kidsByWave.get(w) ?? [];
      arr.push(kid);
      kidsByWave.set(w, arr);
    }

    let maxKidsInWave = 1;
    for (const arr of kidsByWave.values()) {
      arr.sort((a, b) => compareIdentifiers(a.identifier, b.identifier));
      if (arr.length > maxKidsInWave) maxKidsInWave = arr.length;
    }

    const frameW = (maxWave - minWave) * WAVE_GAP_X + NODE_WIDTH + CONTAINER_PAD_X * 2;
    const frameH =
      CONTAINER_HDR_H +
      maxKidsInWave * NODE_HEIGHT +
      Math.max(0, maxKidsInWave - 1) * ROW_GAP_Y +
      CONTAINER_PAD_BOTTOM;
    const frameY = findFreeY(occupiedByWave, minWave, maxWave, frameH);
    const frameX = CANVAS_PAD_X + minWave * WAVE_GAP_X - CONTAINER_PAD_X;
    occupyY(occupiedByWave, minWave, maxWave, frameY, frameY + frameH);

    for (const [w, arr] of kidsByWave.entries()) {
      arr.forEach((kid, idx) => {
        const node: DagNodeLayout = {
          issue: kid,
          bucket: normalizeBucket(kid),
          wave: w,
          x: CANVAS_PAD_X + w * WAVE_GAP_X,
          y: frameY + CONTAINER_HDR_H + idx * (NODE_HEIGHT + ROW_GAP_Y),
          width: NODE_WIDTH,
          height: NODE_HEIGHT,
          parentKey: parent.identifier,
        };
        nodes.push(node);
        nodeByKey.set(kid.identifier, node);
      });
    }

    const doneCount = kids.filter((k) => normalizeBucket(k) === "DONE").length;
    containers.push({
      issue: parent,
      bucket: normalizeBucket(parent),
      minWave,
      maxWave,
      x: frameX,
      y: frameY,
      width: frameW,
      height: frameH,
      childKeys: kids.map((k) => k.identifier),
      doneCount,
      totalCount: kids.length,
    });
  }

  // 2. Place standalone leaf nodes in their topological wave column.
  const standaloneLeaves = visibleIssues
    .filter((i) => !containerKeys.has(i.identifier) && !nodeByKey.has(i.identifier))
    .sort((a, b) => {
      const wa = waveMemo.get(a.identifier) ?? 0;
      const wb = waveMemo.get(b.identifier) ?? 0;
      if (wa !== wb) return wa - wb;
      const ua = a.unlock_count ?? 0;
      const ub = b.unlock_count ?? 0;
      if (ua !== ub) return ub - ua;
      return compareIdentifiers(a.identifier, b.identifier);
    });

  for (const leaf of standaloneLeaves) {
    const w = waveMemo.get(leaf.identifier) ?? 0;
    const y = findFreeY(occupiedByWave, w, w, NODE_HEIGHT);
    const x = CANVAS_PAD_X + w * WAVE_GAP_X;
    occupyY(occupiedByWave, w, w, y, y + NODE_HEIGHT);
    const node: DagNodeLayout = {
      issue: leaf,
      bucket: normalizeBucket(leaf),
      wave: w,
      x,
      y,
      width: NODE_WIDTH,
      height: NODE_HEIGHT,
      parentKey:
        leaf.parent_key && containerKeys.has(leaf.parent_key) ? leaf.parent_key : undefined,
    };
    nodes.push(node);
    nodeByKey.set(leaf.identifier, node);
  }

  // 3. Build SVG edges between placed leaf nodes.
  const edges: DagEdgeLayout[] = [];
  for (const depNode of nodes) {
    for (const blockerKey of depNode.issue.blocked_by ?? []) {
      const fromNode = nodeByKey.get(blockerKey);
      if (!fromNode) continue;
      edges.push({
        id: `${blockerKey}->${depNode.issue.identifier}`,
        fromKey: blockerKey,
        toKey: depNode.issue.identifier,
        status: classifyBlockerEdge(fromNode.issue, depNode.issue, policy),
        d: buildEdgePath(fromNode, depNode),
      });
    }
  }

  // 4. Collect wave columns (for wave headers + mobile Graph tab).
  const waveKeysMap = new Map<number, string[]>();
  let maxWaveIndex = 0;
  for (const n of nodes) {
    if (n.wave > maxWaveIndex) maxWaveIndex = n.wave;
    const list = waveKeysMap.get(n.wave) ?? [];
    list.push(n.issue.identifier);
    waveKeysMap.set(n.wave, list);
  }
  for (const c of containers) {
    if (c.maxWave > maxWaveIndex) maxWaveIndex = c.maxWave;
  }

  const waves: DagWaveColumn[] = [];
  for (let w = 0; w <= maxWaveIndex; w++) {
    waves.push({
      wave: w,
      x: CANVAS_PAD_X + w * WAVE_GAP_X,
      nodeKeys: waveKeysMap.get(w) ?? [],
    });
  }

  let maxRight = 0;
  let maxBottom = 0;
  for (const n of nodes) {
    maxRight = Math.max(maxRight, n.x + n.width);
    maxBottom = Math.max(maxBottom, n.y + n.height);
  }
  for (const c of containers) {
    maxRight = Math.max(maxRight, c.x + c.width);
    maxBottom = Math.max(maxBottom, c.y + c.height);
  }

  return {
    nodes,
    containers,
    edges,
    waves,
    width: maxRight + CANVAS_PAD_X,
    height: maxBottom + CANVAS_PAD_Y,
  };
}
