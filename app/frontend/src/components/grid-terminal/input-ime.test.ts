import { describe, expect, it, vi } from "vitest";
import {
  ImeCompositionController,
  computeImeAnchorPosition,
  isImeComposingKeyEvent,
} from "./input-ime";

describe("input-ime", () => {
  it("tracks compositionstart -> compositionupdate preedit -> single commit on compositionend", () => {
    const onPreeditChange = vi.fn();
    const onCommit = vi.fn();
    const ctl = new ImeCompositionController({ onPreeditChange, onCommit });
    const textarea = document.createElement("textarea");
    textarea.value = "nihao";

    ctl.onCompositionStart();
    expect(ctl.isComposing).toBe(true);

    ctl.onCompositionUpdate("你好");
    expect(ctl.currentPreedit).toBe("你好");
    expect(onPreeditChange).toHaveBeenLastCalledWith("你好");

    // Direct input while composing must not double-commit
    ctl.onDirectInput(textarea);
    expect(onCommit).not.toHaveBeenCalled();

    ctl.onCompositionEnd("你好", textarea);
    expect(ctl.isComposing).toBe(false);
    expect(ctl.currentPreedit).toBe("");
    expect(textarea.value).toBe("");
    expect(onCommit).toHaveBeenCalledTimes(1);
    expect(onCommit).toHaveBeenCalledWith("你好");
  });

  it("detects IME composing key events and clamps cursor-anchored textarea coordinates", () => {
    expect(isImeComposingKeyEvent({ isComposing: true, keyCode: 0 })).toBe(true);
    expect(isImeComposingKeyEvent({ isComposing: false, keyCode: 229 })).toBe(true);
    expect(isImeComposingKeyEvent({ isComposing: false, keyCode: 65 })).toBe(false);

    expect(computeImeAnchorPosition(85, 30, 8, 16, 400, 300)).toEqual({
      left: 392,
      top: 284,
    });
  });
});
