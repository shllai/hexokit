import { describe, expect, it, vi } from "vitest";
import { KeyModifier, TerminalMode } from "@/lib/hexomux/types";
import {
  chunkPastePayloads,
  chunkUtf8Text,
  handleGridTerminalKeyDown,
  handleGridTerminalKeyUp,
} from "./input-keyboard";

function makeKeyEvent(init: Partial<KeyboardEvent> & { key: string; code?: string }): KeyboardEvent {
  return {
    key: init.key,
    code: init.code ?? "",
    shiftKey: init.shiftKey ?? false,
    altKey: init.altKey ?? false,
    ctrlKey: init.ctrlKey ?? false,
    metaKey: init.metaKey ?? false,
    repeat: init.repeat ?? false,
    isComposing: init.isComposing ?? false,
    keyCode: init.keyCode ?? 0,
    getModifierState: () => false,
    preventDefault: vi.fn(),
    stopPropagation: vi.fn(),
  } as unknown as KeyboardEvent;
}

describe("input-keyboard", () => {
  it("yields to global app chords and suppresses IME keydowns", () => {
    const target = { inputText: vi.fn(), inputKey: vi.fn() };
    const actions = {
      hasSelection: () => false,
      onCopySelection: vi.fn(),
      onOpenFind: vi.fn(),
      onScrollPages: vi.fn(),
      onScrollToTop: vi.fn(),
      onScrollToBottom: vi.fn(),
      shouldYieldToAppChord: (e: KeyboardEvent) => e.metaKey && e.code === "KeyK",
    };

    const cmdK = makeKeyEvent({ key: "k", code: "KeyK", metaKey: true });
    expect(
      handleGridTerminalKeyDown(cmdK, {
        modes: 0,
        platform: "mac",
        isOwner: true,
        target,
        actions,
      }),
    ).toBe(false);

    const imeKey = makeKeyEvent({ key: "a", code: "KeyA", isComposing: true });
    expect(
      handleGridTerminalKeyDown(imeKey, {
        modes: 0,
        platform: "mac",
        isOwner: true,
        target,
        actions,
      }),
    ).toBe(false);

    expect(target.inputText).not.toHaveBeenCalled();
    expect(target.inputKey).not.toHaveBeenCalled();
  });

  it("encodes Option as Meta on macOS, Kitty release events, and blocks input when observer", () => {
    const target = { inputText: vi.fn(), inputKey: vi.fn() };
    const actions = {
      hasSelection: () => false,
      onCopySelection: vi.fn(),
      onOpenFind: vi.fn(),
      onScrollPages: vi.fn(),
      onScrollToTop: vi.fn(),
      onScrollToBottom: vi.fn(),
    };

    // macOS Option+P produces composed 'π' in e.key, should emit 'p' + ModifierAlt
    const optP = makeKeyEvent({ key: "π", code: "KeyP", altKey: true });
    expect(
      handleGridTerminalKeyDown(optP, {
        modes: 0,
        platform: "mac",
        macOptionIsMeta: true,
        isOwner: true,
        target,
        actions,
      }),
    ).toBe(true);
    expect(target.inputKey).toHaveBeenCalledWith("p", KeyModifier.Alt, "press");

    // Kitty keyboard release on keyup
    const upA = makeKeyEvent({ key: "a", code: "KeyA" });
    expect(
      handleGridTerminalKeyUp(upA, {
        modes: TerminalMode.KittyKeyboardActive,
        platform: "other",
        isOwner: true,
        target,
      }),
    ).toBe(true);
    expect(target.inputKey).toHaveBeenCalledWith("a", KeyModifier.None, "release");

    // Observer sends zero inputs
    target.inputText.mockClear();
    target.inputKey.mockClear();
    const plain = makeKeyEvent({ key: "x", code: "KeyX" });
    expect(
      handleGridTerminalKeyDown(plain, {
        modes: 0,
        platform: "other",
        isOwner: false,
        target,
        actions,
      }),
    ).toBe(false);
    expect(target.inputText).not.toHaveBeenCalled();
  });

  it("handles local copy, find, scrollback shortcuts, and UTF-8 safe paste chunking", () => {
    const target = { inputText: vi.fn(), inputKey: vi.fn() };
    const actions = {
      hasSelection: () => true,
      onCopySelection: vi.fn(),
      onOpenFind: vi.fn(),
      onScrollPages: vi.fn(),
      onScrollToTop: vi.fn(),
      onScrollToBottom: vi.fn(),
    };

    handleGridTerminalKeyDown(
      makeKeyEvent({ key: "f", code: "KeyF", metaKey: true }),
      { modes: 0, platform: "mac", isOwner: true, target, actions },
    );
    expect(actions.onOpenFind).toHaveBeenCalledTimes(1);

    handleGridTerminalKeyDown(
      makeKeyEvent({ key: "c", code: "KeyC", ctrlKey: true }),
      { modes: 0, platform: "other", isOwner: true, target, actions },
    );
    expect(actions.onCopySelection).toHaveBeenCalledTimes(1);

    handleGridTerminalKeyDown(
      makeKeyEvent({ key: "PageUp", code: "PageUp", shiftKey: true }),
      { modes: 0, platform: "other", isOwner: true, target, actions },
    );
    expect(actions.onScrollPages).toHaveBeenCalledWith(1);

    // UTF-8 multi-byte chunking never splits a 4-byte emoji across boundaries
    const text = "🚀".repeat(5); // 20 UTF-8 bytes
    const chunks = chunkUtf8Text(text, 6); // max 1 emoji (4 bytes) per chunk
    expect(chunks.join("")).toBe(text);
    for (const c of chunks) {
      expect(new TextEncoder().encode(c).byteLength).toBeLessThanOrEqual(6);
      expect(c).not.toContain("\uFFFD");
    }
    const pasteChunks = chunkPastePayloads(text, 8);
    expect(pasteChunks.map((p) => p.data).join("")).toBe(text);
  });
});
