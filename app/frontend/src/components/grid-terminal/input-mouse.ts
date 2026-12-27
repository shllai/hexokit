import {
  KeyModifier,
  TerminalMode,
  type MouseButton,
  type MouseEventKind,
  type MouseTrackingMode,
} from "@/lib/hexomux/types";

export interface MouseCellCoords {
  col: number;
  row: number;
}

export function clientToCellCoords(
  clientX: number,
  clientY: number,
  rect: Pick<DOMRect, "left" | "top">,
  cellWidthCss: number,
  cellHeightCss: number,
  cols: number,
  rows: number,
): MouseCellCoords {
  const cw = Math.max(1, cellWidthCss);
  const ch = Math.max(1, cellHeightCss);
  const col = Math.floor((clientX - rect.left) / cw);
  const row = Math.floor((clientY - rect.top) / ch);
  return {
    col: Math.max(0, Math.min(Math.max(0, cols - 1), col)),
    row: Math.max(0, Math.min(Math.max(0, rows - 1), row)),
  };
}

export function mouseTrackingFromModes(modes: number): MouseTrackingMode {
  if ((modes & TerminalMode.MouseAnyEvent) !== 0) return "anyEvent";
  if ((modes & TerminalMode.MouseButtonEvent) !== 0) return "buttonEvent";
  if ((modes & TerminalMode.MouseX10) !== 0) return "x10";
  return "off";
}

export function shouldForwardMouseToTerminal(
  tracking: MouseTrackingMode,
  shiftKey: boolean,
): boolean {
  return tracking !== "off" && !shiftKey;
}

export function encodeMouseModifiers(
  e: Pick<MouseEvent, "shiftKey" | "altKey" | "ctrlKey">,
): number {
  let mods = KeyModifier.None;
  if (e.shiftKey) mods |= KeyModifier.Shift;
  if (e.altKey) mods |= KeyModifier.Alt;
  if (e.ctrlKey) mods |= KeyModifier.Ctrl;
  return mods;
}

export function mouseButtonFromDomButton(button: number): MouseButton {
  switch (button) {
    case 0:
      return "left";
    case 1:
      return "middle";
    case 2:
      return "right";
    default:
      return `extra:${Math.max(0, Math.min(255, button))}`;
  }
}

export function mouseButtonFromButtonsMask(buttons: number): MouseButton {
  if ((buttons & 1) !== 0) return "left";
  if ((buttons & 4) !== 0) return "middle";
  if ((buttons & 2) !== 0) return "right";
  return "none";
}

export function wheelEventToMouseKinds(
  deltaX: number,
  deltaY: number,
): MouseEventKind[] {
  const kinds: MouseEventKind[] = [];
  if (deltaY < 0) kinds.push("scrollUp");
  else if (deltaY > 0) kinds.push("scrollDown");
  if (deltaX < 0) kinds.push("scrollLeft");
  else if (deltaX > 0) kinds.push("scrollRight");
  return kinds;
}

export class MouseMoveDeduper {
  private lastCol = -1;
  private lastRow = -1;
  private lastButton: MouseButton | null = null;
  private lastMods = -1;

  shouldEmitMove(col: number, row: number, button: MouseButton, mods: number): boolean {
    if (
      this.lastCol === col &&
      this.lastRow === row &&
      this.lastButton === button &&
      this.lastMods === mods
    ) {
      return false;
    }
    this.lastCol = col;
    this.lastRow = row;
    this.lastButton = button;
    this.lastMods = mods;
    return true;
  }

  reset(): void {
    this.lastCol = -1;
    this.lastRow = -1;
    this.lastButton = null;
    this.lastMods = -1;
  }
}

export class FocusTransitionTracker {
  private lastSent: boolean | null = null;

  emitIfNeeded(
    focused: boolean,
    modes: number,
    isOwner: boolean,
    sendFocus: (focused: boolean) => void,
  ): boolean {
    if (!isOwner) return false;
    if ((modes & TerminalMode.FocusReporting) === 0) return false;
    if (this.lastSent === focused) return false;
    this.lastSent = focused;
    sendFocus(focused);
    return true;
  }

  reset(): void {
    this.lastSent = null;
  }
}
