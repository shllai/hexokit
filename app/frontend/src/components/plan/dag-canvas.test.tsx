import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { PlanIssue } from "@/api/client";
import {
  computeWheelZoomScale,
  DagCanvas,
  MAX_SCALE,
  MIN_SCALE,
  normalizeWheelDelta,
  zoomViewportAt,
} from "./dag-canvas";
import { computeDagLayout } from "./dag-layout";

function makeIssue(identifier: string, overrides: Partial<PlanIssue> = {}): PlanIssue {
  return {
    identifier,
    title: `Title ${identifier}`,
    url: `https://linear.app/shl/issue/${identifier}`,
    description: `Desc ${identifier}`,
    kind: "build",
    actor: "ai",
    repo: "hexokit",
    canonical_state: "Ready",
    bucket: "AI_READY",
    unlock_count: 0,
    reason: "",
    blocks: [],
    blocked_by: [],
    unmet_blockers: [],
    canceled_blockers: [],
    result: null,
    tabs: [],
    pr: null,
    ...overrides,
  };
}

function makeSampleLayout() {
  const issues: PlanIssue[] = [
    makeIssue("SHL-9", {
      title: "Multi-repo rollout container",
      canonical_state: "In Progress",
      bucket: "CONTAINER",
      has_sub_issues: true,
    }),
    makeIssue("SHL-10", {
      title: "Backend slice",
      parent_key: "SHL-9",
      canonical_state: "Done",
      bucket: "DONE",
    }),
    makeIssue("SHL-11", {
      title: "Frontend slice",
      parent_key: "SHL-9",
      canonical_state: "Ready",
      bucket: "AI_READY",
      blocked_by: ["SHL-10"],
    }),
  ];
  return computeDagLayout(issues, {
    authority: "build",
    merge_mode: "merge-auto",
    review_cap: 2,
  });
}

function parseCanvasTransform(el: HTMLElement): { x: number; y: number; scale: number } {
  const raw = el.style.transform;
  const match = raw.match(
    /translate\(([-\d.eE]+)px,\s*([-\d.eE]+)px\)\s*scale\(([-\d.eE]+)\)/,
  );
  if (!match) {
    throw new Error(`Unexpected canvas transform: ${raw}`);
  }
  return {
    x: Number(match[1]),
    y: Number(match[2]),
    scale: Number(match[3]),
  };
}

function mockViewportRect(vp: HTMLElement, rect: { left: number; top: number; width: number; height: number }) {
  Object.defineProperty(vp, "clientWidth", { configurable: true, value: rect.width });
  Object.defineProperty(vp, "clientHeight", { configurable: true, value: rect.height });
  vi.spyOn(vp, "getBoundingClientRect").mockReturnValue({
    x: rect.left,
    y: rect.top,
    left: rect.left,
    top: rect.top,
    width: rect.width,
    height: rect.height,
    right: rect.left + rect.width,
    bottom: rect.top + rect.height,
    toJSON: () => ({}),
  });
}

describe("DagCanvas zoom math helpers", () => {
  it("normalizes pixel, line, and page wheel deltaMode cleanly", () => {
    expect(normalizeWheelDelta(12, 0, 600)).toBe(12);
    expect(normalizeWheelDelta(3, 1, 600)).toBe(48);
    expect(normalizeWheelDelta(-1, 2, 600)).toBe(-600);
  });

  it("produces gentle, proportional, bounded exponential zoom steps", () => {
    // Small trackpad scroll tick (4px) changes scale by < 1%, far smaller than old 6% jump
    const smallScrollIn = computeWheelZoomScale(1, -4, false);
    expect(smallScrollIn).toBeGreaterThan(1);
    expect(smallScrollIn - 1).toBeLessThan(0.01);

    // Small trackpad pinch tick (4px, ctrlKey) changes scale gently (< 2%)
    const smallPinchIn = computeWheelZoomScale(1, -4, true);
    expect(smallPinchIn).toBeGreaterThan(1);
    expect(smallPinchIn - 1).toBeLessThan(0.02);

    // Huge single event clamps cleanly instead of rocketing across the full range
    const hugeOut = computeWheelZoomScale(1, 5000, false);
    const clampedOut = computeWheelZoomScale(1, 80, false);
    expect(hugeOut).toBeCloseTo(clampedOut, 10);
    expect(hugeOut).toBeGreaterThan(0.85);
  });

  it("preserves the exact world point under the anchor and stays drift-free at scale bounds", () => {
    const before = { scale: 0.9, x: 42, y: 18 };
    const anchorX = 310;
    const anchorY = 220;
    const worldX = (anchorX - before.x) / before.scale;
    const worldY = (anchorY - before.y) / before.scale;

    const after = zoomViewportAt(before, 1.25, anchorX, anchorY);
    expect((anchorX - after.x) / after.scale).toBeCloseTo(worldX, 8);
    expect((anchorY - after.y) / after.scale).toBeCloseTo(worldY, 8);

    const atMax = { scale: MAX_SCALE, x: -30, y: 15 };
    expect(zoomViewportAt(atMax, MAX_SCALE + 0.5, anchorX, anchorY)).toBe(atMax);

    const atMin = { scale: MIN_SCALE, x: 120, y: 40 };
    expect(zoomViewportAt(atMin, MIN_SCALE - 0.5, anchorX, anchorY)).toBe(atMin);
  });
});

describe("DagCanvas interactions", () => {
  afterEach(() => {
    cleanup();
  });

  it("anchors wheel zoom at the mouse cursor, prevents default, and uses gentle delta steps", () => {
    const layout = makeSampleLayout();
    render(
      <DagCanvas
        layout={layout}
        selectedKey={null}
        filterBucket="ALL"
        onSelectIssue={vi.fn()}
      />,
    );

    const vp = screen.getByTestId("dag-viewport");
    const canvas = screen.getByTestId("dag-canvas");
    mockViewportRect(vp, { left: 100, top: 50, width: 800, height: 600 });

    const before = parseCanvasTransform(canvas);
    const clientX = 100 + 520;
    const clientY = 50 + 340;
    const mx = clientX - 100;
    const my = clientY - 50;
    const worldBeforeX = (mx - before.x) / before.scale;
    const worldBeforeY = (my - before.y) / before.scale;

    // Small trackpad wheel-in tick (deltaY = -4)
    const smallEvent = new WheelEvent("wheel", {
      deltaY: -4,
      deltaMode: 0,
      clientX,
      clientY,
      bubbles: true,
      cancelable: true,
    });
    act(() => {
      vp.dispatchEvent(smallEvent);
    });
    expect(smallEvent.defaultPrevented).toBe(true);

    const afterSmall = parseCanvasTransform(canvas);
    expect(afterSmall.scale).toBeGreaterThan(before.scale);
    expect(afterSmall.scale - before.scale).toBeLessThan(0.01);
    expect((mx - afterSmall.x) / afterSmall.scale).toBeCloseTo(worldBeforeX, 2);
    expect((my - afterSmall.y) / afterSmall.scale).toBeCloseTo(worldBeforeY, 2);

    // Stronger zoom-in followed by zoom-out keeps the same world point pinned
    const biggerEvent = new WheelEvent("wheel", {
      deltaY: -80,
      deltaMode: 0,
      clientX,
      clientY,
      bubbles: true,
      cancelable: true,
    });
    act(() => {
      vp.dispatchEvent(biggerEvent);
    });

    const afterBig = parseCanvasTransform(canvas);
    expect(afterBig.scale).toBeGreaterThan(afterSmall.scale);
    expect(afterBig.x).not.toBeCloseTo(before.x, 1);
    expect((mx - afterBig.x) / afterBig.scale).toBeCloseTo(worldBeforeX, 2);
    expect((my - afterBig.y) / afterBig.scale).toBeCloseTo(worldBeforeY, 2);

    // Pure horizontal scroll (deltaY === 0) does not zoom or preventDefault
    const horizEvent = new WheelEvent("wheel", {
      deltaX: 20,
      deltaY: 0,
      clientX,
      clientY,
      bubbles: true,
      cancelable: true,
    });
    act(() => {
      vp.dispatchEvent(horizEvent);
    });
    expect(horizEvent.defaultPrevented).toBe(false);
    expect(parseCanvasTransform(canvas)).toEqual(afterBig);
  });

  it("anchors + and - zoom buttons at the viewport center", () => {
    const layout = makeSampleLayout();
    render(
      <DagCanvas
        layout={layout}
        selectedKey={null}
        filterBucket="ALL"
        onSelectIssue={vi.fn()}
      />,
    );

    const vp = screen.getByTestId("dag-viewport");
    const canvas = screen.getByTestId("dag-canvas");
    mockViewportRect(vp, { left: 0, top: 0, width: 800, height: 600 });

    const before = parseCanvasTransform(canvas);
    const cx = 400;
    const cy = 300;
    const worldCenterX = (cx - before.x) / before.scale;
    const worldCenterY = (cy - before.y) / before.scale;

    fireEvent.click(screen.getByRole("button", { name: "Zoom in" }));
    const afterIn = parseCanvasTransform(canvas);
    expect(afterIn.scale).toBeGreaterThan(before.scale);
    expect((cx - afterIn.x) / afterIn.scale).toBeCloseTo(worldCenterX, 5);
    expect((cy - afterIn.y) / afterIn.scale).toBeCloseTo(worldCenterY, 5);

    fireEvent.click(screen.getByRole("button", { name: "Zoom out" }));
    const afterOut = parseCanvasTransform(canvas);
    expect(afterOut.scale).toBeCloseTo(before.scale, 5);
    expect((cx - afterOut.x) / afterOut.scale).toBeCloseTo(worldCenterX, 5);
    expect((cy - afterOut.y) / afterOut.scale).toBeCloseTo(worldCenterY, 5);
  });

  it("allows dragging from container body without selecting it, and restricts selection to the container title bar", () => {
    const layout = makeSampleLayout();
    const onSelectIssue = vi.fn();
    render(
      <DagCanvas
        layout={layout}
        selectedKey={null}
        filterBucket="ALL"
        onSelectIssue={onSelectIssue}
      />,
    );

    const vp = screen.getByTestId("dag-viewport");
    const canvas = screen.getByTestId("dag-canvas");
    const frame = screen.getByTestId("container-frame-SHL-9");
    const header = screen.getByTestId("container-header-SHL-9");

    // Outer frame is non-interactive for pointer drag; header bar carries button semantics
    expect(frame).toHaveClass("pointer-events-none");
    expect(frame).not.toHaveAttribute("data-dag-interactive");
    expect(frame).not.toHaveAttribute("role", "button");
    expect(header).toHaveClass("pointer-events-auto", "cursor-pointer");
    expect(header).toHaveAttribute("data-dag-interactive", "true");
    expect(header).toHaveAttribute("role", "button");
    expect(header).toHaveAttribute("tabindex", "0");

    // Pointer-down and drag originating from the container frame body pans the canvas and never selects
    const before = parseCanvasTransform(canvas);
    fireEvent.pointerDown(frame, { button: 0, clientX: 200, clientY: 200 });
    fireEvent.pointerMove(vp, { clientX: 280, clientY: 245 });
    fireEvent.pointerUp(vp, { clientX: 280, clientY: 245 });
    fireEvent.click(frame);

    const afterPan = parseCanvasTransform(canvas);
    expect(afterPan.x).toBeCloseTo(before.x + 80, 5);
    expect(afterPan.y).toBeCloseTo(before.y + 45, 5);
    expect(onSelectIssue).not.toHaveBeenCalled();

    // Non-primary button does not start a drag
    fireEvent.pointerDown(vp, { button: 2, clientX: 300, clientY: 300 });
    fireEvent.pointerMove(vp, { clientX: 360, clientY: 360 });
    fireEvent.pointerUp(vp, { clientX: 360, clientY: 360 });
    expect(parseCanvasTransform(canvas)).toEqual(afterPan);

    // Dragging on the container header does NOT pan; clicking or Enter/Space selects SHL-9
    fireEvent.pointerDown(header, { button: 0, clientX: 200, clientY: 100 });
    fireEvent.pointerMove(vp, { clientX: 260, clientY: 150 });
    fireEvent.pointerUp(vp, { clientX: 260, clientY: 150 });
    expect(parseCanvasTransform(canvas)).toEqual(afterPan);

    fireEvent.click(header);
    expect(onSelectIssue).toHaveBeenCalledTimes(1);
    expect(onSelectIssue).toHaveBeenLastCalledWith("SHL-9");

    fireEvent.keyDown(header, { key: "Enter" });
    expect(onSelectIssue).toHaveBeenCalledTimes(2);
    fireEvent.keyDown(header, { key: " " });
    expect(onSelectIssue).toHaveBeenCalledTimes(3);
  });
});
