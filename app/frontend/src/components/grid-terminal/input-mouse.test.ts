import { describe, expect, it, vi } from "vitest";
import { KeyModifier, TerminalMode } from "@/lib/hexomux/types";
import {
  FocusTransitionTracker,
  MouseMoveDeduper,
  clientToCellCoords,
  encodeMouseModifiers,
  mouseTrackingFromModes,
  shouldForwardMouseToTerminal,
  wheelEventToMouseKinds,
} from "./input-mouse";

describe("input-mouse & focus events", () => {
  it("maps pointer coordinates to clamped 0-based cells and checks Shift bypass", () => {
    const rect = { left: 100, top: 50 };
    expect(clientToCellCoords(118, 84, rect, 8, 16, 80, 24)).toEqual({ col: 2, row: 2 });
    expect(clientToCellCoords(0, 0, rect, 8, 16, 80, 24)).toEqual({ col: 0, row: 0 });
    expect(clientToCellCoords(9999, 9999, rect, 8, 16, 80, 24)).toEqual({ col: 79, row: 23 });

    expect(mouseTrackingFromModes(TerminalMode.MouseButtonEvent)).toBe("buttonEvent");
    expect(shouldForwardMouseToTerminal("buttonEvent", false)).toBe(true);
    expect(shouldForwardMouseToTerminal("buttonEvent", true)).toBe(false);

    expect(encodeMouseModifiers({ shiftKey: true, altKey: true, ctrlKey: false })).toBe(
      KeyModifier.Shift | KeyModifier.Alt,
    );
    expect(wheelEventToMouseKinds(0, -100)).toEqual(["scrollUp"]);
    expect(wheelEventToMouseKinds(10, 10)).toEqual(["scrollDown", "scrollRight"]);
  });

  it("deduplicates redundant cell moves and focus transitions", () => {
    const deduper = new MouseMoveDeduper();
    expect(deduper.shouldEmitMove(5, 5, "left", 0)).toBe(true);
    expect(deduper.shouldEmitMove(5, 5, "left", 0)).toBe(false);
    expect(deduper.shouldEmitMove(6, 5, "left", 0)).toBe(true);

    const sendFocus = vi.fn();
    const tracker = new FocusTransitionTracker();
    // Ignored when ModeFocusReporting is off or not owner
    expect(tracker.emitIfNeeded(true, 0, true, sendFocus)).toBe(false);
    expect(tracker.emitIfNeeded(true, TerminalMode.FocusReporting, false, sendFocus)).toBe(false);

    expect(tracker.emitIfNeeded(true, TerminalMode.FocusReporting, true, sendFocus)).toBe(true);
    expect(tracker.emitIfNeeded(true, TerminalMode.FocusReporting, true, sendFocus)).toBe(false);
    expect(tracker.emitIfNeeded(false, TerminalMode.FocusReporting, true, sendFocus)).toBe(true);
    expect(sendFocus.mock.calls).toEqual([[true], [false]]);
  });
});
