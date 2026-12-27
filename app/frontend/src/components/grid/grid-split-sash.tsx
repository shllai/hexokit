import { useRef, useState } from "react";
import { clampSplitWeightsDrag, equalizeWeights } from "@/lib/grid-layout";
import type { SplitDir } from "@/types/grid";

export interface GridSplitSashProps {
  path: number[];
  dir: SplitDir;
  index: number;
  weights: number[];
  containerRef: React.RefObject<HTMLDivElement | null>;
  onPreviewWeights: (path: number[], weights: number[]) => void;
  onCommitWeights: (path: number[], weights: number[]) => void;
}

export function GridSplitSash({
  path,
  dir,
  index,
  weights,
  containerRef,
  onPreviewWeights,
  onCommitWeights,
}: GridSplitSashProps) {
  const [dragging, setDragging] = useState(false);
  const weightsRef = useRef(weights);
  weightsRef.current = weights;

  const isHorizontalSplit = dir === "h";

  const handlePointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    const container = containerRef.current;
    if (!container) return;
    e.preventDefault();
    e.stopPropagation();

    const rect = container.getBoundingClientRect();
    const totalGap = Math.max(0, weightsRef.current.length - 1) * 6;
    const containerAxisPx = Math.max(
      1,
      (isHorizontalSplit ? rect.width : rect.height) - totalGap,
    );
    const startPos = isHorizontalSplit ? e.clientX : e.clientY;
    const baseWeights = [...weightsRef.current];
    let latestWeights = baseWeights;
    let moved = false;

    setDragging(true);

    const onMove = (moveEv: PointerEvent) => {
      const curPos = isHorizontalSplit ? moveEv.clientX : moveEv.clientY;
      const deltaPx = curPos - startPos;
      if (Math.abs(deltaPx) < 2 && !moved) return;
      moved = true;
      latestWeights = clampSplitWeightsDrag(baseWeights, index, deltaPx, containerAxisPx, dir);
      onPreviewWeights(path, latestWeights);
    };

    const onUp = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onUp);
      setDragging(false);
      if (moved) {
        onCommitWeights(path, latestWeights);
      }
    };

    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onUp);
  };

  const handleDoubleClick = (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    onCommitWeights(path, equalizeWeights(weights.length));
  };

  return (
    <div
      role="separator"
      aria-orientation={isHorizontalSplit ? "vertical" : "horizontal"}
      aria-label={`Resize ${isHorizontalSplit ? "horizontal" : "vertical"} split`}
      data-testid={`grid-sash-${path.length ? path.join("-") : "root"}-${index}`}
      onPointerDown={handlePointerDown}
      onDoubleClick={handleDoubleClick}
      className={`shrink-0 select-none touch-none transition-colors ${
        isHorizontalSplit ? "w-[6px] h-full cursor-col-resize" : "h-[6px] w-full cursor-row-resize"
      } ${dragging ? "bg-accent" : "bg-border/80 hover:bg-accent/70"}`}
      title="Drag to resize · Double-click to equalize"
    />
  );
}
