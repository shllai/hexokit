import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ChromeProvider } from "@/contexts/chrome-context";
import { setComposeStripFocused } from "@/lib/compose-strip-events";
import { KeyModifier } from "@/lib/hexomux/types";
import { stubMatchMedia } from "@/test-utils/match-media";
import type { LayoutStackNode, Surface } from "@/types/grid";
import { GridMobileStackBar } from "./grid-mobile-stack-bar";
import { registerActiveGridTerminal } from "./surfaces/grid-active-terminal";

const STACKS: LayoutStackNode[] = [
  { type: "stack", id: "stk_1", active_surface_id: "sfc_term", surface_ids: ["sfc_term"] },
  { type: "stack", id: "stk_2", active_surface_id: "sfc_web", surface_ids: ["sfc_web"] },
];

const SURFACES: Record<string, Surface> = {
  sfc_term: { id: "sfc_term", kind: "terminal", resource_id: "res_1", title: "Shell" },
  sfc_web: { id: "sfc_web", kind: "webview", resource_id: "res_2", title: "Docs" },
};

describe("GridMobileStackBar", () => {
  let unregisterTerminal: (() => void) | null = null;
  const sendKey = vi.fn(() => true);
  const sendText = vi.fn(() => true);
  const sendPaste = vi.fn(() => true);
  const sendRaw = vi.fn(() => true);
  const focusTerminal = vi.fn();

  beforeEach(() => {
    localStorage.clear();
    localStorage.setItem("hexokit-compose-strip", "false");
    setComposeStripFocused(false);
    sendKey.mockClear().mockReturnValue(true);
    sendText.mockClear().mockReturnValue(true);
    sendPaste.mockClear().mockReturnValue(true);
    sendRaw.mockClear().mockReturnValue(true);
    focusTerminal.mockClear();
    stubMatchMedia((q) => q === "(pointer: coarse)" || q === "(any-pointer: coarse)");

    unregisterTerminal = registerActiveGridTerminal({
      surfaceId: "sfc_term",
      muxId: "ws_1",
      terminalId: 1,
      title: "Shell",
      canWrite: () => true,
      sendKey,
      sendText,
      sendPaste,
      sendRaw,
      focusTerminal,
    });
  });

  afterEach(() => {
    unregisterTerminal?.();
    unregisterTerminal = null;
    setComposeStripFocused(false);
    cleanup();
    vi.unstubAllGlobals();
    localStorage.clear();
  });

  it("renders stack pills, add/close controls, compose toggle, and terminal key controls sending via grid-active-terminal", () => {
    const onSelectStack = vi.fn();
    const onAddSurface = vi.fn();
    const onCloseActiveSurface = vi.fn();

    render(
      <ChromeProvider>
        <GridMobileStackBar
          stacks={STACKS}
          focusedStackId="stk_1"
          surfaces={SURFACES}
          onSelectStack={onSelectStack}
          onAddSurface={onAddSurface}
          onCloseActiveSurface={onCloseActiveSurface}
        />
      </ChromeProvider>,
    );

    expect(screen.getByRole("toolbar", { name: "Terminal keys" })).toBeInTheDocument();
    expect(screen.getByTestId("grid-mobile-stack-pill-0")).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByTestId("grid-mobile-stack-pill-1")).toHaveAttribute("aria-pressed", "false");

    // Tab sends directly to active Grid terminal
    fireEvent.click(screen.getByRole("button", { name: "Tab" }));
    expect(sendKey).toHaveBeenCalledWith("Tab", KeyModifier.None, "press");

    // Ctrl latch + Fn -> Arrow combines Ctrl+Up
    fireEvent.click(screen.getByRole("button", { name: "Control" }));
    expect(screen.getByRole("button", { name: "Control" })).toHaveAttribute("aria-pressed", "true");
    fireEvent.click(screen.getByRole("button", { name: "Function keys" }));
    expect(screen.getByTestId("grid-mobile-fn-menu")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Up arrow" }));
    expect(sendKey).toHaveBeenLastCalledWith("Up", KeyModifier.Ctrl, "press");
    expect(screen.getByRole("button", { name: "Control" })).toHaveAttribute("aria-pressed", "false");

    // Option latch + F5 -> Alt+F5
    fireEvent.click(screen.getByRole("menuitemcheckbox", { name: "Option" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "F5" }));
    expect(sendKey).toHaveBeenLastCalledWith("F5", KeyModifier.Alt, "press");
    expect(screen.queryByTestId("grid-mobile-fn-menu")).toBeNull();

    // Compose toggle updates aria-pressed and activates blinking caret
    const composeBtn = screen.getByTestId("grid-mobile-compose-toggle");
    expect(composeBtn).toHaveAttribute("aria-pressed", "false");
    fireEvent.click(composeBtn);
    expect(composeBtn).toHaveAttribute("aria-pressed", "true");
    expect(composeBtn.querySelector(".rk-compose-caret")).not.toBeNull();

    // Stack pill, add, close callbacks preserved
    fireEvent.click(screen.getByTestId("grid-mobile-stack-pill-1"));
    expect(onSelectStack).toHaveBeenCalledWith("stk_2");
    fireEvent.click(screen.getByTestId("grid-mobile-add-surface"));
    expect(onAddSurface).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId("grid-mobile-close-surface"));
    expect(onCloseActiveSurface).toHaveBeenCalledTimes(1);
  });

  it("bridges armed Ctrl/Alt modifiers on keydown and detaches cleanly when compose owns focus on coarse pointers", () => {
    render(
      <ChromeProvider>
        <GridMobileStackBar
          stacks={STACKS}
          focusedStackId="stk_1"
          surfaces={SURFACES}
          onSelectStack={vi.fn()}
          onAddSurface={vi.fn()}
          onCloseActiveSurface={vi.fn()}
        />
      </ChromeProvider>,
    );

    // Arm Ctrl and press 'c' -> sends Ctrl+c
    fireEvent.click(screen.getByRole("button", { name: "Control" }));
    act(() => {
      document.dispatchEvent(new KeyboardEvent("keydown", { key: "c", bubbles: true, cancelable: true }));
    });
    expect(sendKey).toHaveBeenLastCalledWith("c", KeyModifier.Ctrl, "press");

    // Re-arm Ctrl, then focus compose -> toolbar hides and armed modifier does NOT intercept keystrokes
    fireEvent.click(screen.getByRole("button", { name: "Control" }));
    act(() => {
      setComposeStripFocused(true);
    });
    expect(screen.queryByRole("toolbar", { name: "Terminal keys" })).toBeNull();

    sendKey.mockClear();
    const composeEv = new KeyboardEvent("keydown", { key: "x", bubbles: true, cancelable: true });
    act(() => {
      document.dispatchEvent(composeEv);
    });
    expect(composeEv.defaultPrevented).toBe(false);
    expect(sendKey).not.toHaveBeenCalled();

    // Blur compose -> terminal key toolbar returns
    act(() => {
      setComposeStripFocused(false);
    });
    expect(screen.getByRole("toolbar", { name: "Terminal keys" })).toBeInTheDocument();
  });

  it("omits terminal key toolbar when focused stack is non-terminal", () => {
    render(
      <ChromeProvider>
        <GridMobileStackBar
          stacks={STACKS}
          focusedStackId="stk_2"
          surfaces={SURFACES}
          onSelectStack={vi.fn()}
          onAddSurface={vi.fn()}
          onCloseActiveSurface={vi.fn()}
        />
      </ChromeProvider>,
    );

    expect(screen.queryByRole("toolbar", { name: "Terminal keys" })).toBeNull();
    expect(screen.getByTestId("grid-mobile-stack-pill-1")).toHaveAttribute("aria-pressed", "true");
  });
});
