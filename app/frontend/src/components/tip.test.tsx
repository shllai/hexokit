import { describe, it, expect, vi, afterEach } from "vitest";
import { render, screen, fireEvent, act, cleanup } from "@testing-library/react";
import { Tip, TipGroup, TIP_OPEN_DELAY_MS, TIP_WARM_WINDOW_MS } from "@/components/tip";
import { stubMatchMedia } from "@/test-utils/match-media";

/**
 * Unit tests for the tier-1 `Tip` tooltip (260722-73al). Interaction depth
 * (warm-cluster sweeps, viewport flipping) is covered by the e2e spec
 * (tests/e2e/tooltips.spec.ts); these tests pin the component contract:
 * content slots, ARIA wiring, focus-open, coarse-pointer suppression, and the
 * label-less pass-through.
 */

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  // Tests that stub matchMedia clean up here so jsdom's default (undefined —
  // useCoarsePointer treats it as a fine pointer) is restored between tests.
  delete (window as { matchMedia?: unknown }).matchMedia;
});

/** Install a matchMedia stub whose `(pointer: coarse)` answer is true. */
function stubCoarsePointer() {
  stubMatchMedia((query) => ["(pointer: coarse)", "(any-pointer: coarse)"].includes(query));
}

describe("Tip — content and ARIA", () => {
  it("opens on focus and renders the label with role=tooltip + aria-describedby", () => {
    render(
      <Tip label="Refresh page">
        <button aria-label="Refresh page">R</button>
      </Tip>,
    );
    const button = screen.getByRole("button", { name: "Refresh page" });
    expect(screen.queryByRole("tooltip")).toBeNull();
    expect(button).not.toHaveAttribute("aria-describedby");

    // Keyboard focus opens immediately (no delay). jsdom always passes the
    // :focus-visible check inside floating-ui's useFocus.
    act(() => {
      fireEvent.focus(button);
    });
    const tooltip = screen.getByRole("tooltip");
    expect(tooltip).toHaveTextContent("Refresh page");
    // The tooltip pattern: the anchored control is described by the tip.
    expect(button.getAttribute("aria-describedby")).toBe(tooltip.id);
  });

  it("renders the optional keycap chip and dim modifier note", () => {
    render(
      <Tip label="Send" kbd="Enter" note="⇧click: force">
        <button aria-label="Send text">Send</button>
      </Tip>,
    );
    act(() => {
      fireEvent.focus(screen.getByRole("button", { name: "Send text" }));
    });
    const tooltip = screen.getByRole("tooltip");
    // The kbd slot renders as a real <kbd> keycap chip, not inline text.
    const kbd = tooltip.querySelector("kbd");
    expect(kbd).not.toBeNull();
    expect(kbd).toHaveTextContent("Enter");
    expect(tooltip).toHaveTextContent("⇧click: force");
  });

  it("adds no wrapper element and sets no native title on the child", () => {
    const { container } = render(
      <Tip label="Back">
        <button aria-label="Go back">←</button>
      </Tip>,
    );
    // Clone-child API: the button is the container's direct child (layout and
    // the top-bar width probe see the identical DOM).
    expect(container.firstElementChild?.tagName).toBe("BUTTON");
    expect(container.firstElementChild).not.toHaveAttribute("title");
  });

  it("opens after the hover delay and closes on Escape", () => {
    vi.useFakeTimers();
    render(
      <Tip label="Forward">
        <button aria-label="Go forward">→</button>
      </Tip>,
    );
    const button = screen.getByRole("button", { name: "Go forward" });
    act(() => {
      fireEvent.mouseEnter(button);
    });
    // Not yet: the 300ms open delay is pending.
    expect(screen.queryByRole("tooltip")).toBeNull();
    act(() => {
      vi.advanceTimersByTime(TIP_OPEN_DELAY_MS);
    });
    expect(screen.getByRole("tooltip")).toHaveTextContent("Forward");

    act(() => {
      fireEvent.keyDown(document, { key: "Escape" });
    });
    expect(screen.queryByRole("tooltip")).toBeNull();
  });

  it("preserves the child DOM element identity when activating Floating UI on focus", () => {
    render(
      <Tip label="Keep node">
        <button aria-label="Keep node">K</button>
      </Tip>,
    );
    const before = screen.getByRole("button", { name: "Keep node" });
    act(() => {
      fireEvent.focus(before);
    });
    const after = screen.getByRole("button", { name: "Keep node" });
    expect(after).toBe(before);
    expect(screen.getByRole("tooltip")).toHaveTextContent("Keep node");
  });

  it("works inside a TipGroup provider and cools back to the 300ms delay after the warm window expires", () => {
    vi.useFakeTimers();
    render(
      <TipGroup>
        <Tip label="First">
          <button aria-label="First">1</button>
        </Tip>
        <Tip label="Second">
          <button aria-label="Second">2</button>
        </Tip>
      </TipGroup>,
    );
    const first = screen.getByRole("button", { name: "First" });
    const second = screen.getByRole("button", { name: "Second" });

    // Open First via hover, then close and wait past the 500 ms warm window.
    act(() => {
      fireEvent.mouseEnter(first);
      vi.advanceTimersByTime(TIP_OPEN_DELAY_MS);
    });
    expect(screen.getByRole("tooltip")).toHaveTextContent("First");

    act(() => {
      fireEvent.mouseLeave(first);
    });
    expect(screen.queryByRole("tooltip")).toBeNull();

    // Within the 500 ms warm window, sweeping to Second opens quickly.
    act(() => {
      fireEvent.mouseEnter(second);
      vi.advanceTimersByTime(5);
    });
    expect(screen.getByRole("tooltip")).toHaveTextContent("Second");

    // Close Second and wait past the 500 ms warm window so the group cools down.
    act(() => {
      fireEvent.mouseLeave(second);
    });
    act(() => {
      vi.advanceTimersByTime(TIP_WARM_WINDOW_MS + 100);
    });
    expect(screen.queryByRole("tooltip")).toBeNull();

    // After cooldown, First must require the full 300 ms open delay again.
    act(() => {
      fireEvent.mouseEnter(first);
      vi.advanceTimersByTime(TIP_OPEN_DELAY_MS - 50);
    });
    expect(screen.queryByRole("tooltip")).toBeNull();
    act(() => {
      vi.advanceTimersByTime(50);
    });
    expect(screen.getByRole("tooltip")).toHaveTextContent("First");
  });

  it("clears open state and pending hover timer when label becomes undefined and later returns", () => {
    vi.useFakeTimers();
    const { rerender } = render(
      <Tip label="Temporary">
        <button aria-label="Temp">T</button>
      </Tip>,
    );
    const btn = screen.getByRole("button", { name: "Temp" });
    act(() => {
      fireEvent.focus(btn);
    });
    expect(screen.getByRole("tooltip")).toHaveTextContent("Temporary");

    // Disable by dropping label, then re-enable: tooltip must stay closed.
    rerender(
      <Tip label={undefined}>
        <button aria-label="Temp">T</button>
      </Tip>,
    );
    expect(screen.queryByRole("tooltip")).toBeNull();

    rerender(
      <Tip label="Temporary">
        <button aria-label="Temp">T</button>
      </Tip>,
    );
    expect(screen.queryByRole("tooltip")).toBeNull();
  });
});

describe("Tip — suppression", () => {
  it("renders nothing under a coarse pointer (child untouched, no ARIA wiring)", () => {
    stubCoarsePointer();
    render(
      <Tip label="Unpin from board">
        <button aria-label="Unpin from board">✕</button>
      </Tip>,
    );
    const button = screen.getByRole("button", { name: "Unpin from board" });
    act(() => {
      fireEvent.focus(button);
      fireEvent.mouseEnter(button);
    });
    expect(screen.queryByRole("tooltip")).toBeNull();
    expect(button).not.toHaveAttribute("aria-describedby");
  });

  it("passes the child through untouched when label is absent", () => {
    render(
      <Tip label={undefined}>
        <button aria-label="Copy version">v1.0.0</button>
      </Tip>,
    );
    const button = screen.getByRole("button", { name: "Copy version" });
    act(() => {
      fireEvent.focus(button);
    });
    expect(screen.queryByRole("tooltip")).toBeNull();
    expect(button).not.toHaveAttribute("aria-describedby");
  });
});
