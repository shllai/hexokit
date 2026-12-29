import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { PlanBucket } from "@/api/client";
import { controlClass } from "@/components/control";
import { formatPlanTabLabel } from "@/lib/plan-address";
import type { DagLayoutResult } from "./dag-layout";
import { BUCKET_META, describePRPill, KIND_BADGE_CLASS } from "./plan-buckets";

export const MIN_SCALE = 0.45;
export const MAX_SCALE = 1.5;

const DEFAULT_VIEWPORT_WIDTH = 760;
const DEFAULT_VIEWPORT_HEIGHT = 540;
const BUTTON_ZOOM_STEP = 0.1;
const DOM_DELTA_LINE = 1;
const DOM_DELTA_PAGE = 2;
const LINE_HEIGHT_PX = 16;
const MAX_WHEEL_DELTA_PX = 80;
const WHEEL_ZOOM_SENSITIVITY = 0.0012;
const PINCH_ZOOM_SENSITIVITY = 0.004;

export interface DagViewportTransform {
  scale: number;
  x: number;
  y: number;
}

export function clampScale(scale: number): number {
  return Math.min(MAX_SCALE, Math.max(MIN_SCALE, scale));
}

export function normalizeWheelDelta(
  deltaY: number,
  deltaMode: number,
  pageHeight: number = DEFAULT_VIEWPORT_HEIGHT,
): number {
  if (deltaMode === DOM_DELTA_LINE) {
    return deltaY * LINE_HEIGHT_PX;
  }
  if (deltaMode === DOM_DELTA_PAGE) {
    return deltaY * (pageHeight > 0 ? pageHeight : DEFAULT_VIEWPORT_HEIGHT);
  }
  return deltaY;
}

export function computeWheelZoomScale(
  currentScale: number,
  normalizedDeltaPx: number,
  isPinch: boolean,
): number {
  const clamped = Math.max(
    -MAX_WHEEL_DELTA_PX,
    Math.min(MAX_WHEEL_DELTA_PX, normalizedDeltaPx),
  );
  const sensitivity = isPinch ? PINCH_ZOOM_SENSITIVITY : WHEEL_ZOOM_SENSITIVITY;
  return clampScale(currentScale * Math.exp(-clamped * sensitivity));
}

export function zoomViewportAt(
  view: DagViewportTransform,
  targetScale: number,
  anchorX: number,
  anchorY: number,
): DagViewportTransform {
  const nextScale = clampScale(targetScale);
  if (nextScale === view.scale) return view;
  const worldX = (anchorX - view.x) / view.scale;
  const worldY = (anchorY - view.y) / view.scale;
  return {
    scale: nextScale,
    x: anchorX - worldX * nextScale,
    y: anchorY - worldY * nextScale,
  };
}

export function DagCanvas({
  layout,
  selectedKey,
  filterBucket,
  onSelectIssue,
  fitSignal = 0,
  hiddenCanceledCount = 0,
}: {
  layout: DagLayoutResult;
  selectedKey: string | null;
  filterBucket: PlanBucket | "ALL";
  onSelectIssue: (key: string) => void;
  fitSignal?: number;
  hiddenCanceledCount?: number;
}) {
  const viewportRef = useRef<HTMLDivElement>(null);
  const [view, setView] = useState<DagViewportTransform>({ scale: 1, x: 0, y: 0 });
  const dragRef = useRef<{ active: boolean; sx: number; sy: number; px: number; py: number }>({
    active: false,
    sx: 0,
    sy: 0,
    px: 0,
    py: 0,
  });
  const didInitialFitRef = useRef(false);

  const fitDag = useCallback(() => {
    const vp = viewportRef.current;
    const w = vp?.clientWidth || DEFAULT_VIEWPORT_WIDTH;
    const h = vp?.clientHeight || DEFAULT_VIEWPORT_HEIGHT;
    const gw = Math.max(layout.width, 320);
    const gh = Math.max(layout.height, 260);
    const nextScale = Number(
      Math.min(1, Math.max(0.55, Math.min((w - 20) / gw, (h - 32) / gh))).toFixed(2),
    );
    const nextX = Math.max(6, Math.round((w - gw * nextScale) / 2));
    setView({ scale: nextScale, x: nextX, y: 6 });
  }, [layout.height, layout.width]);

  const zoomByButton = useCallback((delta: number) => {
    const vp = viewportRef.current;
    const rect = vp?.getBoundingClientRect();
    const width = rect && rect.width > 0 ? rect.width : vp?.clientWidth || DEFAULT_VIEWPORT_WIDTH;
    const height =
      rect && rect.height > 0 ? rect.height : vp?.clientHeight || DEFAULT_VIEWPORT_HEIGHT;
    const cx = width / 2;
    const cy = height / 2;
    setView((prev) => zoomViewportAt(prev, Number((prev.scale + delta).toFixed(2)), cx, cy));
  }, []);

  useEffect(() => {
    if (layout.width <= 0) return;
    if (!didInitialFitRef.current) {
      didInitialFitRef.current = true;
      fitDag();
    }
  }, [fitDag, layout.width]);

  useEffect(() => {
    if (fitSignal > 0 && layout.width > 0) {
      fitDag();
    }
  }, [fitDag, fitSignal, layout.width]);

  // Native non-passive listener so preventDefault() blocks browser pinch-zoom/scroll.
  useEffect(() => {
    const vp = viewportRef.current;
    if (!vp) return;

    const onWheel = (e: WheelEvent) => {
      const rect = vp.getBoundingClientRect();
      const pageHeight =
        rect.height > 0 ? rect.height : vp.clientHeight || DEFAULT_VIEWPORT_HEIGHT;
      const normalizedDelta = normalizeWheelDelta(e.deltaY, e.deltaMode, pageHeight);
      if (normalizedDelta === 0) return;

      e.preventDefault();
      const mx = e.clientX - rect.left;
      const my = e.clientY - rect.top;
      const isPinch = e.ctrlKey || e.metaKey;
      setView((prev) => {
        const nextScale = computeWheelZoomScale(prev.scale, normalizedDelta, isPinch);
        return zoomViewportAt(prev, nextScale, mx, my);
      });
    };

    vp.addEventListener("wheel", onWheel, { passive: false });
    return () => vp.removeEventListener("wheel", onWheel);
  }, []);

  const visibleKeys = useMemo(() => {
    const vis = new Set<string>();
    for (const node of layout.nodes) {
      if (filterBucket === "ALL" || node.bucket === filterBucket) {
        vis.add(node.issue.identifier);
        if (node.parentKey) vis.add(node.parentKey);
      }
    }
    for (const cont of layout.containers) {
      if (filterBucket === "ALL" || cont.bucket === filterBucket) {
        vis.add(cont.issue.identifier);
      }
    }
    return vis;
  }, [filterBucket, layout.containers, layout.nodes]);

  const handlePointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    const target = e.target instanceof Element ? e.target : null;
    if (target?.closest("[data-dag-interactive]")) return;
    dragRef.current = {
      active: true,
      sx: e.clientX,
      sy: e.clientY,
      px: view.x,
      py: view.y,
    };
  };

  const handlePointerMove = (e: React.PointerEvent<HTMLDivElement>) => {
    if (!dragRef.current.active) return;
    const nextX = dragRef.current.px + (e.clientX - dragRef.current.sx);
    const nextY = dragRef.current.py + (e.clientY - dragRef.current.sy);
    setView((prev) => ({ ...prev, x: nextX, y: nextY }));
  };

  const stopDrag = () => {
    dragRef.current.active = false;
  };

  return (
    <div
      ref={viewportRef}
      data-testid="dag-viewport"
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={stopDrag}
      onPointerCancel={stopDrag}
      onPointerLeave={stopDrag}
      className="relative min-h-[520px] flex-1 cursor-grab select-none overflow-hidden bg-bg-primary active:cursor-grabbing"
      style={{
        backgroundImage:
          "radial-gradient(circle at 1px 1px, color-mix(in srgb, var(--color-border) 42%, transparent) 1px, transparent 0)",
        backgroundSize: "20px 20px",
      }}
    >
      {layout.nodes.length === 0 && layout.containers.length === 0 ? (
        <div className="flex h-full min-h-[420px] items-center justify-center p-6 text-xs text-text-secondary">
          {hiddenCanceledCount > 0
            ? "All issues in this plan are canceled. Enable Show canceled to view them."
            : "No issues found in this plan."}
        </div>
      ) : (
        <div
          data-testid="dag-canvas"
          className="absolute left-0 top-0 origin-top-left"
          style={{
            width: `${layout.width}px`,
            height: `${layout.height}px`,
            transform: `translate(${view.x}px, ${view.y}px) scale(${view.scale})`,
          }}
        >
          {/* Wave column headers */}
          {layout.waves.map((col) => (
            <div
              key={col.wave}
              className="absolute top-2.5 font-mono text-[10px] font-bold uppercase tracking-wider text-text-secondary"
              style={{ left: `${col.x}px` }}
            >
              Wave {col.wave}
            </div>
          ))}

          {/* Parent -> Sub-Issue CONTAINER frames */}
          {layout.containers.map((cont) => {
            const key = cont.issue.identifier;
            const selected = key === selectedKey;
            const dimmed = filterBucket !== "ALL" && !visibleKeys.has(key);
            const pct =
              cont.totalCount > 0 ? Math.round((cont.doneCount / cont.totalCount) * 100) : 0;
            return (
              <div
                key={key}
                data-testid={`container-frame-${key}`}
                className={`pointer-events-none absolute z-[1] rounded-[10px] border-[1.5px] transition-opacity ${
                  selected
                    ? "border-solid border-signal-purple ring-2 ring-signal-purple/30"
                    : "border-dashed border-signal-purple/65"
                } ${dimmed ? "opacity-25" : "opacity-100"}`}
                style={{
                  left: `${cont.x}px`,
                  top: `${cont.y}px`,
                  width: `${cont.width}px`,
                  height: `${cont.height}px`,
                  background: "color-mix(in srgb, var(--color-signal-purple) 6%, var(--color-bg-card))",
                }}
              >
                <div
                  role="button"
                  tabIndex={0}
                  data-dag-interactive="true"
                  data-testid={`container-header-${key}`}
                  aria-label={`Container ${key}: ${cont.issue.title} (${cont.doneCount}/${cont.totalCount} sub-issues Done)`}
                  onClick={(e) => {
                    e.stopPropagation();
                    onSelectIssue(key);
                  }}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" || e.key === " ") {
                      e.preventDefault();
                      onSelectIssue(key);
                    }
                  }}
                  className="pointer-events-auto cursor-pointer rounded-t-[8.5px] pb-1.5 transition-colors hover:bg-signal-purple/10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-signal-purple/60"
                >
                  <div className="flex items-center justify-between gap-2 border-b border-dashed border-signal-purple/35 px-3 py-1.5 font-mono">
                    <span className="text-[11px] font-bold text-signal-purple">▭ {key}</span>
                    <span
                      className={`rounded-full border px-1.5 py-0.5 text-[9px] font-semibold leading-none ${BUCKET_META[cont.bucket].chipClass}`}
                    >
                      {cont.bucket}
                    </span>
                    <span className="ml-auto text-[10px] text-text-secondary">
                      {cont.doneCount}/{cont.totalCount} sub-issues Done
                    </span>
                  </div>
                  <div className="truncate px-3 pt-1 text-[11.5px] font-semibold text-text-primary">
                    {cont.issue.title}
                  </div>
                  <div className="mx-3 mt-1.5 h-[3px] overflow-hidden rounded-sm bg-bg-inset">
                    <div
                      className="h-full bg-signal-purple transition-all"
                      style={{ width: `${pct}%` }}
                    />
                  </div>
                </div>
              </div>
            );
          })}

          {/* SVG cubic Bézier dependency edges */}
          <svg
            aria-hidden="true"
            className="pointer-events-none absolute inset-0 z-[3]"
            width={layout.width}
            height={layout.height}
          >
            <defs>
              <marker id="dag-m-pending" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
                <path d="M0 1 L10 5 L0 9z" fill="var(--color-border)" />
              </marker>
              <marker id="dag-m-satisfied" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
                <path d="M0 1 L10 5 L0 9z" fill="var(--color-accent-green)" />
              </marker>
              <marker id="dag-m-stacked" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
                <path d="M0 1 L10 5 L0 9z" fill="#22d3ee" />
              </marker>
              <marker id="dag-m-canceled" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
                <path d="M0 1 L10 5 L0 9z" fill="var(--color-signal-red)" />
              </marker>
              <marker id="dag-m-hi" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
                <path d="M0 1 L10 5 L0 9z" fill="var(--color-accent-bright)" />
              </marker>
            </defs>
            {layout.edges.map((edge) => {
              const highlighted = edge.fromKey === selectedKey || edge.toKey === selectedKey;
              const dimmed =
                filterBucket !== "ALL" &&
                !visibleKeys.has(edge.fromKey) &&
                !visibleKeys.has(edge.toKey);

              let stroke = "var(--color-border)";
              let dash: string | undefined;
              let marker = "url(#dag-m-pending)";
              if (edge.status === "satisfied") {
                stroke = "color-mix(in srgb, var(--color-accent-green) 72%, var(--color-border))";
                marker = "url(#dag-m-satisfied)";
              } else if (edge.status === "stacked") {
                stroke = "#22d3ee";
                dash = "5 3";
                marker = "url(#dag-m-stacked)";
              } else if (edge.status === "canceled") {
                stroke = "var(--color-signal-red)";
                dash = "3 3";
                marker = "url(#dag-m-canceled)";
              }
              if (highlighted) {
                stroke = "var(--color-accent-bright)";
                marker = "url(#dag-m-hi)";
              }

              return (
                <path
                  key={edge.id}
                  data-edge-id={edge.id}
                  data-edge-status={edge.status}
                  d={edge.d}
                  fill="none"
                  stroke={stroke}
                  strokeWidth={highlighted ? 2.5 : edge.status === "canceled" ? 2 : 1.7}
                  strokeDasharray={dash}
                  opacity={dimmed ? 0.14 : 1}
                  markerEnd={marker}
                />
              );
            })}
          </svg>

          {/* Leaf issue cards */}
          {layout.nodes.map((node) => {
            const iss = node.issue;
            const bm = BUCKET_META[node.bucket];
            const selected = iss.identifier === selectedKey;
            const dimmed = filterBucket !== "ALL" && !visibleKeys.has(iss.identifier);
            const tab = iss.tabs[0];
            const prInfo = describePRPill(iss.pr);
            const kindCls = KIND_BADGE_CLASS[iss.kind] ?? "text-text-secondary border-border bg-bg-inset";

            return (
              <button
                key={iss.identifier}
                type="button"
                data-dag-interactive="true"
                data-testid={`dag-node-${iss.identifier}`}
                aria-pressed={selected}
                onClick={(e) => {
                  e.stopPropagation();
                  onSelectIssue(iss.identifier);
                }}
                className={`absolute z-[4] flex flex-col justify-between rounded-[7px] border-[1.5px] bg-bg-card px-2.5 py-1.5 text-left transition-all hover:border-accent ${bm.nodeAccentClass} ${
                  selected
                    ? "border-accent-bright ring-2 ring-accent/35"
                    : "border-border"
                } ${dimmed ? "opacity-22" : ""}`}
                style={{
                  left: `${node.x}px`,
                  top: `${node.y}px`,
                  width: `${node.width}px`,
                  height: `${node.height}px`,
                }}
              >
                <div className="flex w-full items-center justify-between gap-1 font-mono text-[10.5px] font-bold">
                  <span className="truncate text-text-secondary">
                    {iss.identifier}
                    {node.parentKey && (
                      <span className="ml-1 font-medium text-signal-purple">
                        ⊂{node.parentKey}
                      </span>
                    )}
                  </span>
                  <span
                    className={`shrink-0 rounded-full border px-1.5 py-0.5 text-[9px] font-semibold leading-none ${bm.chipClass}`}
                  >
                    {bm.short}
                  </span>
                </div>

                <div
                  className={`line-clamp-2 text-[11.5px] font-semibold leading-snug ${
                    node.bucket === "CANCELED"
                      ? "text-text-secondary line-through"
                      : "text-text-primary"
                  }`}
                >
                  {iss.title}
                </div>

                <div className="flex w-full flex-wrap items-center gap-1">
                  {iss.kind && (
                    <span
                      className={`rounded-full border px-1.5 py-0.5 font-mono text-[9px] font-semibold leading-none ${kindCls}`}
                    >
                      {iss.kind}
                    </span>
                  )}
                  {iss.repo && (
                    <span className="rounded-full border border-border bg-bg-card px-1.5 py-0.5 font-mono text-[9px] font-semibold leading-none text-text-secondary">
                      {iss.repo}
                    </span>
                  )}
                  {tab && (
                    <span className="inline-flex items-center gap-1 rounded border border-cyan-400/40 bg-bg-inset px-1 py-0.5 font-mono text-[9px] font-semibold leading-none text-cyan-400">
                      <span className="h-1.5 w-1.5 rounded-full bg-current" />
                      {formatPlanTabLabel(tab)} {tab.agent_state ?? "live"}
                    </span>
                  )}
                  {prInfo && (
                    <span
                      className={`inline-flex items-center rounded border px-1 py-0.5 font-mono text-[9px] font-semibold leading-none ${prInfo.toneClass}`}
                    >
                      {prInfo.text}
                    </span>
                  )}
                  {node.bucket === "HITL_ACTIONABLE" && (iss.unlock_count ?? 0) > 0 && (
                    <span className="ml-auto font-mono text-[9.5px] font-bold text-signal-yellow">
                      ⚡{iss.unlock_count}
                    </span>
                  )}
                </div>
              </button>
            );
          })}
        </div>
      )}

      {/* Zoom controls */}
      <div
        data-dag-interactive="true"
        className="absolute bottom-2.5 left-2.5 z-15 flex items-center gap-1 rounded-md border border-border bg-bg-card/90 p-1 backdrop-blur-xs"
      >
        <button
          type="button"
          aria-label="Zoom out"
          onClick={() => zoomByButton(-BUTTON_ZOOM_STEP)}
          className={controlClass({ variant: "icon" })}
        >
          −
        </button>
        <button
          type="button"
          aria-label="Fit DAG"
          onClick={fitDag}
          className={`${controlClass({ variant: "wide" })} px-2 text-[11px]`}
        >
          Fit
        </button>
        <button
          type="button"
          aria-label="Zoom in"
          onClick={() => zoomByButton(BUTTON_ZOOM_STEP)}
          className={controlClass({ variant: "icon" })}
        >
          +
        </button>
        <span
          data-testid="dag-zoom-pct"
          className="px-1.5 font-mono text-[10px] text-text-secondary"
        >
          {Math.round(view.scale * 100)}%
        </span>
      </div>

      {/* Edge & container legend */}
      <div className="pointer-events-none absolute bottom-2.5 right-2.5 z-15 hidden flex-wrap gap-2.5 rounded-md border border-border bg-bg-card/90 px-2.5 py-1 font-mono text-[10px] text-text-secondary backdrop-blur-xs sm:flex">
        <span className="text-accent-green">━━ Done</span>
        <span className="text-cyan-400">┅┅ Stacked (In Review)</span>
        <span className="text-signal-red">┄┄ Canceled (Fail-Closed)</span>
        <span className="text-signal-purple">▭ CONTAINER</span>
      </div>
    </div>
  );
}
