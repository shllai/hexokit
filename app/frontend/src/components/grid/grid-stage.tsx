import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  GRID_SPLIT_GAP_PX,
  MIN_TILE_H,
  MIN_TILE_W,
  computeGridGeometry,
  findGridStack,
  resolveGridDropTarget,
  type GridDropTarget,
} from "@/lib/grid-layout";
import type {
  LayoutNode,
  ReconciledResource,
  ReconciledSurface,
  Resource,
  SplitDir,
  Surface,
  SurfaceKind,
  Tab,
} from "@/types/grid";
import { GridSplitSash } from "./grid-split-sash";
import { GridStack, type GridStackChipDragStart } from "./grid-stack";

export interface GridStageProps {
  tab: Tab;
  tabs: Tab[];
  surfaces: Record<string, Surface>;
  resources: Record<string, Resource>;
  reconciledSurfaces?: Record<string, ReconciledSurface>;
  detachedResources?: ReconciledResource[];
  defaultCwd?: string;
  focusedStackId: string | null;
  maximizedStackId: string | null;
  guiCapture: boolean;
  mutating?: boolean;
  shouldReclaimChord?: (kind: SurfaceKind, e: KeyboardEvent) => boolean;
  onFocusStack: (stackId: string) => void;
  onSelectSurface: (surfaceId: string) => void;
  onReorderStack: (stackId: string, surfaceIds: string[]) => void;
  onCommitSplitWeights: (path: number[], weights: number[]) => void;
  onAddSurface: (stackId: string, kind: SurfaceKind) => void;
  onAttachResource: (stackId: string, resourceId: string) => void;
  onMoveSurface: (opts: {
    surface_id: string;
    target_tab_id: string;
    target_stack_id?: string;
    split_dir?: SplitDir;
    split_after?: boolean;
    split_ratio?: number;
    split_root?: boolean;
  }) => void;
  onSmartCloseSurface: (surfaceId: string) => void;
  onDetachSurface: (surfaceId: string) => void;
  onRequestTerminateSurface: (surfaceId: string) => void;
  onToggleMaximize: (stackId: string) => void;
  onCopySurfaceLink: (surfaceId: string) => void;
  onRespawnResource: (resourceId: string) => void;
  onRetryReconcile: () => void;
  onUpdateWebviewUrl: (surfaceId: string, url: string) => void;
  onToggleGuiCapture: () => void;
  onHoverSidebarTabDrop?: (tabId: string | null) => void;
}

function pathKey(path: number[]): string {
  return path.length === 0 ? "root" : path.join(".");
}

export function GridStage({
  tab,
  tabs,
  surfaces,
  resources,
  reconciledSurfaces,
  detachedResources = [],
  defaultCwd,
  focusedStackId,
  maximizedStackId,
  guiCapture,
  mutating = false,
  shouldReclaimChord,
  onFocusStack,
  onSelectSurface,
  onReorderStack,
  onCommitSplitWeights,
  onAddSurface,
  onAttachResource,
  onMoveSurface,
  onSmartCloseSurface,
  onDetachSurface,
  onRequestTerminateSurface,
  onToggleMaximize,
  onCopySurfaceLink,
  onRespawnResource,
  onRetryReconcile,
  onUpdateWebviewUrl,
  onToggleGuiCapture,
  onHoverSidebarTabDrop,
}: GridStageProps) {
  const stageRef = useRef<HTMLDivElement>(null);
  const splitRefs = useRef<Map<string, HTMLDivElement | null>>(new Map());
  const [previewWeightsMap, setPreviewWeightsMap] = useState<Record<string, number[]>>({});
  const [activeDrag, setActiveDrag] = useState<GridStackChipDragStart | null>(null);
  const [dropTarget, setDropTarget] = useState<GridDropTarget | null>(null);
  const [pointerPos, setPointerPos] = useState<{ x: number; y: number } | null>(null);
  const dragCallbacksRef = useRef({ onMoveSurface, onHoverSidebarTabDrop });
  dragCallbacksRef.current = { onMoveSurface, onHoverSidebarTabDrop };

  useEffect(() => {
    setPreviewWeightsMap({});
  }, [tab.id, tab.layout]);

  const handlePreviewWeights = useCallback((path: number[], weights: number[]) => {
    setPreviewWeightsMap((prev) => ({ ...prev, [pathKey(path)]: weights }));
  }, []);

  const handleCommitWeights = useCallback(
    (path: number[], weights: number[]) => {
      setPreviewWeightsMap((prev) => {
        const next = { ...prev };
        delete next[pathKey(path)];
        return next;
      });
      onCommitSplitWeights(path, weights);
    },
    [onCommitSplitWeights],
  );

  // Track stage + sidebar cross-tab drag while dragging a surface chip out of a stack header.
  useEffect(() => {
    if (!activeDrag) return;
    let latestTarget: GridDropTarget | null = null;
    let latestHoverTabId: string | null = null;

    const updateHit = (clientX: number, clientY: number) => {
      setPointerPos({ x: clientX, y: clientY });

      // 1. Check sidebar tab drop targets first.
      let foundTabId: string | null = null;
      const tabEls = document.querySelectorAll<HTMLElement>("[data-grid-tab-drop]");
      tabEls.forEach((el) => {
        const r = el.getBoundingClientRect();
        if (
          clientX >= r.left &&
          clientX <= r.right &&
          clientY >= r.top &&
          clientY <= r.bottom
        ) {
          const tid = el.getAttribute("data-grid-tab-drop");
          if (tid && tid !== tab.id) {
            foundTabId = tid;
          }
        }
      });

      if (foundTabId !== latestHoverTabId) {
        latestHoverTabId = foundTabId;
        dragCallbacksRef.current.onHoverSidebarTabDrop?.(foundTabId);
      }

      if (foundTabId) {
        latestTarget = null;
        setDropTarget(null);
        return;
      }

      // 2. Hit-test stage drop-zone grammar.
      const stageEl = stageRef.current;
      if (!stageEl || !tab.layout) {
        latestTarget = null;
        setDropTarget(null);
        return;
      }
      const sr = stageEl.getBoundingClientRect();
      const localBox = { x: 0, y: 0, w: sr.width, h: sr.height };
      const geom = computeGridGeometry(tab.layout, localBox, GRID_SPLIT_GAP_PX);
      const target = resolveGridDropTarget(
        localBox,
        geom.stacks,
        { x: clientX - sr.left, y: clientY - sr.top },
        activeDrag.surfaceId,
        activeDrag.stackId,
        GRID_SPLIT_GAP_PX,
      );
      latestTarget = target;
      setDropTarget(target);
    };

    updateHit(activeDrag.startX, activeDrag.startY);

    const onMove = (e: PointerEvent) => {
      updateHit(e.clientX, e.clientY);
    };

    const onUp = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onUp);
      dragCallbacksRef.current.onHoverSidebarTabDrop?.(null);

      if (latestHoverTabId) {
        dragCallbacksRef.current.onMoveSurface({
          surface_id: activeDrag.surfaceId,
          target_tab_id: latestHoverTabId,
        });
      } else if (latestTarget && latestTarget.valid) {
        if (latestTarget.kind === "stack" && latestTarget.targetStackId) {
          dragCallbacksRef.current.onMoveSurface({
            surface_id: activeDrag.surfaceId,
            target_tab_id: tab.id,
            target_stack_id: latestTarget.targetStackId,
          });
        } else if (latestTarget.kind === "split" && latestTarget.splitDir) {
          dragCallbacksRef.current.onMoveSurface({
            surface_id: activeDrag.surfaceId,
            target_tab_id: tab.id,
            target_stack_id: latestTarget.targetStackId,
            split_dir: latestTarget.splitDir,
            split_after: latestTarget.splitAfter,
            split_ratio: 0.5,
          });
        } else if (latestTarget.kind === "root-split" && latestTarget.splitDir) {
          dragCallbacksRef.current.onMoveSurface({
            surface_id: activeDrag.surfaceId,
            target_tab_id: tab.id,
            split_dir: latestTarget.splitDir,
            split_after: latestTarget.splitAfter,
            split_ratio: 0.5,
            split_root: true,
          });
        }
      }

      setActiveDrag(null);
      setDropTarget(null);
      setPointerPos(null);
    };

    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onUp);
    return () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onUp);
    };
  }, [activeDrag, tab.id, tab.layout]);

  const maximizedStack = useMemo(() => {
    if (!maximizedStackId || !tab.layout) return null;
    return findGridStack(tab.layout, maximizedStackId);
  }, [maximizedStackId, tab.layout]);

  const canSplitMore = useMemo(() => {
    const stageEl = stageRef.current;
    if (!stageEl) return true;
    const r = stageEl.getBoundingClientRect();
    return r.width / 2 >= MIN_TILE_W || r.height / 2 >= MIN_TILE_H;
  }, [tab.layout]);

  const renderNode = (node: LayoutNode, path: number[]): React.ReactNode => {
    if (node.type === "stack") {
      return (
        <GridStack
          key={node.id}
          stack={node}
          tabs={tabs}
          activeTabId={tab.id}
          surfaces={surfaces}
          resources={resources}
          reconciledSurfaces={reconciledSurfaces}
          detachedResources={detachedResources}
          defaultCwd={defaultCwd}
          isFocused={node.id === focusedStackId}
          isMaximized={node.id === maximizedStackId}
          guiCapture={guiCapture && node.id === focusedStackId}
          mutating={mutating}
          canSplitMore={canSplitMore}
          shouldReclaimChord={shouldReclaimChord}
          onFocusStack={onFocusStack}
          onSelectSurface={onSelectSurface}
          onReorderStack={onReorderStack}
          onAddSurface={onAddSurface}
          onAttachResource={onAttachResource}
          onSplitOutSurface={(surfaceId, stackId, dir, after) =>
            onMoveSurface({
              surface_id: surfaceId,
              target_tab_id: tab.id,
              target_stack_id: stackId,
              split_dir: dir,
              split_after: after,
              split_ratio: 0.5,
            })
          }
          onMoveSurfaceToTab={(surfaceId, targetTabId) =>
            onMoveSurface({ surface_id: surfaceId, target_tab_id: targetTabId })
          }
          onSmartCloseSurface={onSmartCloseSurface}
          onDetachSurface={onDetachSurface}
          onRequestTerminateSurface={onRequestTerminateSurface}
          onToggleMaximize={onToggleMaximize}
          onCopySurfaceLink={onCopySurfaceLink}
          onRespawnResource={onRespawnResource}
          onRetryReconcile={onRetryReconcile}
          onUpdateWebviewUrl={onUpdateWebviewUrl}
          onToggleGuiCapture={onToggleGuiCapture}
          onStartChipStageDrag={setActiveDrag}
        />
      );
    }

    const key = pathKey(path);
    const activeWeights = previewWeightsMap[key] ?? node.weights;
    const isH = node.dir === "h";
    const splitBoxRef = {
      get current() {
        return splitRefs.current.get(key) ?? null;
      },
    };

    return (
      <div
        key={`split-${key}`}
        ref={(el) => {
          if (el) splitRefs.current.set(key, el);
          else splitRefs.current.delete(key);
        }}
        data-testid={`grid-split-${key}`}
        data-split-dir={node.dir}
        className={`h-full w-full min-h-0 min-w-0 flex ${isH ? "flex-row" : "flex-col"}`}
      >
        {node.children.map((child, idx) => {
          const weight = activeWeights[idx] ?? 1 / node.children.length;
          return (
            <Fragment key={`child-${key}-${idx}`}>
              <div
                className="min-h-0 min-w-0 flex"
                style={{ flex: `${weight} 1 0%` }}
              >
                {renderNode(child, [...path, idx])}
              </div>
              {idx < node.children.length - 1 && (
                <GridSplitSash
                  path={path}
                  dir={node.dir}
                  index={idx}
                  weights={activeWeights}
                  containerRef={splitBoxRef}
                  onPreviewWeights={handlePreviewWeights}
                  onCommitWeights={handleCommitWeights}
                />
              )}
            </Fragment>
          );
        })}
      </div>
    );
  };

  if (!tab.layout) {
    return null;
  }

  return (
    <div
      ref={stageRef}
      data-testid="grid-stage"
      className="h-full w-full min-h-0 min-w-0 relative overflow-hidden bg-bg-chrome"
    >
      {maximizedStack ? (
        <div className="h-full w-full min-h-0 min-w-0" data-testid="grid-maximized-stage">
          {renderNode(maximizedStack, [])}
        </div>
      ) : (
        renderNode(tab.layout, [])
      )}

      {/* Drop-zone preview overlay */}
      {dropTarget && (
        <div
          data-testid="grid-drop-preview"
          data-drop-valid={dropTarget.valid ? "true" : "false"}
          data-drop-kind={dropTarget.kind}
          style={{
            left: dropTarget.previewRect.x,
            top: dropTarget.previewRect.y,
            width: dropTarget.previewRect.w,
            height: dropTarget.previewRect.h,
          }}
          className={`pointer-events-none absolute z-30 rounded border-2 flex items-center justify-center transition-all duration-75 ${
            dropTarget.valid
              ? "border-accent bg-accent/15 text-accent"
              : "border-red-400 border-dashed bg-red-500/15 text-red-300"
          }`}
        >
          <span className="px-2.5 py-1 rounded bg-bg-primary/90 border border-current text-xs font-mono shadow">
            {dropTarget.label}
          </span>
        </div>
      )}

      {/* Floating drag ghost pill */}
      {activeDrag && pointerPos && (
        <div
          style={{ left: pointerPos.x + 12, top: pointerPos.y + 12 }}
          className="pointer-events-none fixed z-50 px-2 py-1 rounded border border-accent bg-bg-card text-text-primary text-xs font-mono shadow-lg"
        >
          {activeDrag.title}
        </div>
      )}
    </div>
  );
}
