import { useCallback, useEffect, useRef, useState } from "react";
import { useOccludes } from "@/hooks/use-occludes";

export const PLAN_INSPECTOR_WIDTH_STORAGE_KEY = "hexokit-plan-inspector-width";
export const PLAN_INSPECTOR_DEFAULT_WIDTH = 342;
export const PLAN_INSPECTOR_MIN_WIDTH = 280;
export const PLAN_INSPECTOR_MAX_WIDTH = 680;
export const PLAN_INSPECTOR_MAX_RATIO = 0.6;
export const PLAN_INSPECTOR_KEYBOARD_STEP = 24;
export const PLAN_INSPECTOR_KEYBOARD_SHIFT_STEP = 48;

export function computeMaxInspectorWidth(containerWidth: number): number {
  if (!Number.isFinite(containerWidth) || containerWidth <= 0) {
    return PLAN_INSPECTOR_MAX_WIDTH;
  }
  return Math.max(
    PLAN_INSPECTOR_MIN_WIDTH,
    Math.min(PLAN_INSPECTOR_MAX_WIDTH, Math.floor(containerWidth * PLAN_INSPECTOR_MAX_RATIO)),
  );
}

export function clampInspectorWidth(width: number, maxWidth: number): number {
  const effectiveMax = Math.max(PLAN_INSPECTOR_MIN_WIDTH, maxWidth);
  return Math.round(Math.min(Math.max(width, PLAN_INSPECTOR_MIN_WIDTH), effectiveMax));
}

function readViewportFallbackWidth(): number {
  if (typeof window !== "undefined" && Number.isFinite(window.innerWidth) && window.innerWidth > 0) {
    return window.innerWidth;
  }
  return 1280;
}

function readStoredInspectorWidth(): number {
  if (typeof window === "undefined") return PLAN_INSPECTOR_DEFAULT_WIDTH;
  try {
    const raw = window.localStorage.getItem(PLAN_INSPECTOR_WIDTH_STORAGE_KEY);
    if (raw === null || raw.trim() === "") return PLAN_INSPECTOR_DEFAULT_WIDTH;
    const parsed = Number(raw);
    if (!Number.isFinite(parsed) || parsed <= 0) return PLAN_INSPECTOR_DEFAULT_WIDTH;
    return clampInspectorWidth(parsed, PLAN_INSPECTOR_MAX_WIDTH);
  } catch {
    return PLAN_INSPECTOR_DEFAULT_WIDTH;
  }
}

function writeStoredInspectorWidth(width: number): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.setItem(PLAN_INSPECTOR_WIDTH_STORAGE_KEY, String(Math.round(width)));
  } catch {
    // Ignore storage quota/security failures (e.g. private browsing).
  }
}

export interface PlanInspectorResizeState {
  containerRef: (el: HTMLDivElement | null) => void;
  width: number;
  maxWidth: number;
  isDragging: boolean;
  resetWidth: () => void;
  handlePointerDown: (e: React.PointerEvent<HTMLDivElement>) => void;
  handleDoubleClick: () => void;
  handleKeyDown: (e: React.KeyboardEvent<HTMLDivElement>) => void;
}

/**
 * Desktop drag-resize state for the `/plan/$id` Issue Inspector right panel.
 * Captures the pointer on the divider element, registers transient overlay
 * occlusion while dragging, clamps rendered width to `[280, min(680, 60%)]`
 * on container/window resize, and persists the viewer's preferred width to
 * `localStorage["hexokit-plan-inspector-width"]`.
 */
export function usePlanInspectorResize(): PlanInspectorResizeState {
  const [containerEl, setContainerEl] = useState<HTMLDivElement | null>(null);
  const [preferredWidth, setPreferredWidth] = useState<number>(() => readStoredInspectorWidth());
  const [dragWidth, setDragWidth] = useState<number | null>(null);
  const [isDragging, setIsDragging] = useState(false);
  const [measuredContainerWidth, setMeasuredContainerWidth] = useState<number>(() =>
    readViewportFallbackWidth(),
  );

  const cleanupRef = useRef<(() => void) | null>(null);

  useOccludes("transient", isDragging);

  useEffect(() => {
    const measure = () => {
      const elWidth = containerEl?.clientWidth ?? 0;
      setMeasuredContainerWidth(elWidth > 0 ? elWidth : readViewportFallbackWidth());
    };

    measure();

    let observer: ResizeObserver | null = null;
    if (containerEl && typeof ResizeObserver !== "undefined") {
      observer = new ResizeObserver(measure);
      observer.observe(containerEl);
    }

    if (typeof window !== "undefined") {
      window.addEventListener("resize", measure);
    }

    return () => {
      observer?.disconnect();
      if (typeof window !== "undefined") {
        window.removeEventListener("resize", measure);
      }
    };
  }, [containerEl]);

  const maxWidth = computeMaxInspectorWidth(measuredContainerWidth);
  const width = clampInspectorWidth(dragWidth ?? preferredWidth, maxWidth);

  const maxWidthRef = useRef(maxWidth);
  maxWidthRef.current = maxWidth;
  const widthRef = useRef(width);
  widthRef.current = width;

  const commitWidth = useCallback((next: number) => {
    const clamped = clampInspectorWidth(next, maxWidthRef.current);
    setPreferredWidth(clamped);
    writeStoredInspectorWidth(clamped);
  }, []);

  const resetWidth = useCallback(() => {
    commitWidth(PLAN_INSPECTOR_DEFAULT_WIDTH);
  }, [commitWidth]);

  const handlePointerDown = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    e.preventDefault();
    cleanupRef.current?.();

    const el = e.currentTarget;
    const pointerId = e.pointerId;
    el.setPointerCapture?.(pointerId);

    setIsDragging(true);
    document.body.style.cursor = "col-resize";

    const startX = e.clientX;
    const startWidth = widthRef.current;
    let latestWidth = startWidth;

    const handlePointerMove = (ev: PointerEvent) => {
      // Right-side panel: dragging left decreases clientX and widens the panel.
      const next = clampInspectorWidth(startWidth + (startX - ev.clientX), maxWidthRef.current);
      latestWidth = next;
      setDragWidth(next);
    };

    const releaseListeners = () => {
      if (el.hasPointerCapture?.(pointerId)) {
        el.releasePointerCapture(pointerId);
      }
      document.body.style.cursor = "";
      document.removeEventListener("pointermove", handlePointerMove);
      document.removeEventListener("pointerup", handleEnd);
      document.removeEventListener("pointercancel", handleEnd);
      cleanupRef.current = null;
    };

    const handleEnd = () => {
      releaseListeners();
      setIsDragging(false);
      setDragWidth(null);
      setPreferredWidth(latestWidth);
      writeStoredInspectorWidth(latestWidth);
    };

    cleanupRef.current = releaseListeners;
    document.addEventListener("pointermove", handlePointerMove);
    document.addEventListener("pointerup", handleEnd);
    document.addEventListener("pointercancel", handleEnd);
  }, []);

  useEffect(() => {
    return () => {
      cleanupRef.current?.();
    };
  }, []);

  const handleDoubleClick = useCallback(() => {
    resetWidth();
  }, [resetWidth]);

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent<HTMLDivElement>) => {
      const step = e.shiftKey ? PLAN_INSPECTOR_KEYBOARD_SHIFT_STEP : PLAN_INSPECTOR_KEYBOARD_STEP;
      switch (e.key) {
        case "ArrowLeft":
          e.preventDefault();
          commitWidth(widthRef.current + step);
          break;
        case "ArrowRight":
          e.preventDefault();
          commitWidth(widthRef.current - step);
          break;
        case "Home":
          e.preventDefault();
          commitWidth(PLAN_INSPECTOR_MIN_WIDTH);
          break;
        case "End":
          e.preventDefault();
          commitWidth(maxWidthRef.current);
          break;
        case "Enter":
          e.preventDefault();
          resetWidth();
          break;
        default:
          break;
      }
    },
    [commitWidth, resetWidth],
  );

  return {
    containerRef: setContainerEl,
    width,
    maxWidth,
    isDragging,
    resetWidth,
    handlePointerDown,
    handleDoubleClick,
    handleKeyDown,
  };
}
