import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { PlanBucket } from "@/api/client";
import { controlClass } from "@/components/control";
import { formatPlanTabLabel } from "@/lib/plan-address";
import type { DagLayoutResult } from "./dag-layout";
import { BUCKET_META, describePRPill, KIND_BADGE_CLASS } from "./plan-buckets";

const MIN_SCALE = 0.45;
const MAX_SCALE = 1.5;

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
  const [scale, setScale] = useState(1);
  const [pan, setPan] = useState({ x: 0, y: 0 });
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
    const w = vp?.clientWidth || 760;
    const h = vp?.clientHeight || 540;
    const gw = Math.max(layout.width, 320);
    const gh = Math.max(layout.height, 260);
    const nextScale = Number(
      Math.min(1, Math.max(0.55, Math.min((w - 20) / gw, (h - 32) / gh))).toFixed(2),
    );
    const nextX = Math.max(6, Math.round((w - gw * nextScale) / 2));
    setScale(nextScale);
    setPan({ x: nextX, y: 6 });
  }, [layout.height, layout.width]);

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
    const target = e.target instanceof Element ? e.target : null;
    if (target?.closest("[data-dag-interactive]")) return;
    dragRef.current = {
      active: true,
      sx: e.clientX,
      sy: e.clientY,
      px: pan.x,
      py: pan.y,
    };
  };

  const handlePointerMove = (e: React.PointerEvent<HTMLDivElement>) => {
    if (!dragRef.current.active) return;
    setPan({
      x: dragRef.current.px + (e.clientX - dragRef.current.sx),
      y: dragRef.current.py + (e.clientY - dragRef.current.sy),
    });
  };

  const stopDrag = () => {
    dragRef.current.active = false;
  };

  const handleWheel = (e: React.WheelEvent<HTMLDivElement>) => {
    if (!e.ctrlKey && !e.metaKey && Math.abs(e.deltaY) < 4) return;
    const step = e.deltaY > 0 ? -0.06 : 0.06;
    setScale((prev) => Number(Math.min(MAX_SCALE, Math.max(MIN_SCALE, prev + step)).toFixed(2)));
  };

  return (
    <div
      ref={viewportRef}
      data-testid="dag-viewport"
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={stopDrag}
      onPointerLeave={stopDrag}
      onWheel={handleWheel}
      className="relative min-h-[520px] flex-1 cursor-grab overflow-hidden bg-bg-primary active:cursor-grabbing"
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
            transform: `translate(${pan.x}px, ${pan.y}px) scale(${scale})`,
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
                role="button"
                tabIndex={0}
                data-dag-interactive="true"
                data-testid={`container-frame-${key}`}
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
                className={`absolute z-[1] cursor-pointer rounded-[10px] border-[1.5px] transition-opacity ${
                  selected
                    ? "border-solid border-signal-purple ring-2 ring-signal-purple/30"
                    : "border-dashed border-signal-purple/65 hover:border-signal-purple"
                } ${dimmed ? "opacity-25" : "opacity-100"}`}
                style={{
                  left: `${cont.x}px`,
                  top: `${cont.y}px`,
                  width: `${cont.width}px`,
                  height: `${cont.height}px`,
                  background: "color-mix(in srgb, var(--color-signal-purple) 6%, var(--color-bg-card))",
                }}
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
          onClick={() =>
            setScale((s) => Number(Math.max(MIN_SCALE, s - 0.1).toFixed(2)))
          }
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
          onClick={() =>
            setScale((s) => Number(Math.min(MAX_SCALE, s + 0.1).toFixed(2)))
          }
          className={controlClass({ variant: "icon" })}
        >
          +
        </button>
        <span
          data-testid="dag-zoom-pct"
          className="px-1.5 font-mono text-[10px] text-text-secondary"
        >
          {Math.round(scale * 100)}%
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
