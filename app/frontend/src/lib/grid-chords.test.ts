import { afterEach, describe, expect, it } from "vitest";
import {
  DEFAULT_BINDINGS,
  KEYBINDINGS_STORAGE_KEY,
  resolveBindings,
} from "./keybindings";
import { GRID_ACTION_TO_BINDING_ID, matchGridChord } from "./grid-chords";

function keyEv(
  partial: Partial<Pick<KeyboardEvent, "code" | "key" | "altKey" | "shiftKey" | "ctrlKey" | "metaKey">> & {
    code: string;
  },
) {
  return {
    key: "",
    altKey: false,
    shiftKey: false,
    ctrlKey: false,
    metaKey: false,
    ...partial,
  };
}

describe("matchGridChord (registry-backed)", () => {
  afterEach(() => {
    localStorage.clear();
  });

  it("maps every GridChordAction except restore-maximize to a registered binding id", () => {
    expect(GRID_ACTION_TO_BINDING_ID["restore-maximize"]).toBeNull();
    expect(GRID_ACTION_TO_BINDING_ID["focus-prev-stack"]).toBe("grid-focus-prev-stack");
    expect(GRID_ACTION_TO_BINDING_ID["focus-next-stack"]).toBe("grid-focus-next-stack");
    expect(GRID_ACTION_TO_BINDING_ID["prev-surface"]).toBe("grid-prev-surface");
    expect(GRID_ACTION_TO_BINDING_ID["next-surface"]).toBe("grid-next-surface");
    expect(GRID_ACTION_TO_BINDING_ID["toggle-maximize"]).toBe("grid-toggle-maximize");
    expect(GRID_ACTION_TO_BINDING_ID["terminate-surface"]).toBe("grid-terminate-surface");
    expect(GRID_ACTION_TO_BINDING_ID["toggle-gui-capture"]).toBe("gui-capture-toggle");
  });

  it("retires legacy ad-hoc Alt+* chords when not bound in registry", () => {
    for (const ev of [
      keyEv({ code: "ArrowLeft", altKey: true }),
      keyEv({ code: "ArrowRight", altKey: true }),
      keyEv({ code: "ArrowUp", altKey: true }),
      keyEv({ code: "ArrowDown", altKey: true }),
      keyEv({ code: "BracketLeft", altKey: true }),
      keyEv({ code: "BracketRight", altKey: true }),
      keyEv({ code: "KeyM", altKey: true }),
      keyEv({ code: "KeyW", altKey: true }),
      keyEv({ code: "KeyW", altKey: true, shiftKey: true }),
      keyEv({ code: "KeyN", altKey: true }),
      keyEv({ code: "KeyB", altKey: true }),
      keyEv({ code: "KeyG", altKey: true, shiftKey: true }),
    ]) {
      expect(matchGridChord(ev, { platform: "other", shell: true })).toBeNull();
      expect(matchGridChord(ev, { platform: "mac", shell: true })).toBeNull();
    }
  });

  it("matches default registry-backed chords on Win/Linux and macOS", () => {
    expect(
      matchGridChord(keyEv({ code: "Digit5", shiftKey: true, ctrlKey: true }), {
        platform: "other",
        shell: true,
      }),
    ).toBe("focus-prev-stack");
    expect(
      matchGridChord(keyEv({ code: "Digit6", shiftKey: true, ctrlKey: true }), {
        platform: "other",
        shell: true,
      }),
    ).toBe("focus-next-stack");
    expect(
      matchGridChord(keyEv({ code: "BracketLeft", shiftKey: true, ctrlKey: true }), {
        platform: "other",
        shell: true,
      }),
    ).toBe("prev-surface");
    expect(
      matchGridChord(keyEv({ code: "BracketRight", altKey: true, metaKey: true }), {
        platform: "mac",
        shell: true,
      }),
    ).toBe("next-surface");
    expect(
      matchGridChord(keyEv({ code: "KeyZ", shiftKey: true, ctrlKey: true }), {
        platform: "other",
        shell: true,
      }),
    ).toBe("toggle-maximize");
    expect(
      matchGridChord(keyEv({ code: "KeyX", shiftKey: true, ctrlKey: true }), {
        platform: "other",
        shell: true,
      }),
    ).toBe("terminate-surface");
    expect(
      matchGridChord(keyEv({ code: "KeyX", shiftKey: true, ctrlKey: true }), {
        platform: "other",
        shell: true,
        suppressPlainKey: true,
      }),
    ).toBeNull();
  });

  it("honors localStorage['hexokit-keybindings'] user overrides including during GUI capture", () => {
    localStorage.setItem(
      KEYBINDINGS_STORAGE_KEY,
      JSON.stringify({
        "grid-toggle-maximize": { code: "KeyU", tier: "shifted" },
        "gui-capture-toggle": { code: "KeyY", tier: "shifted" },
      }),
    );

    expect(
      matchGridChord(keyEv({ code: "KeyU", shiftKey: true, ctrlKey: true }), {
        platform: "other",
        shell: true,
      }),
    ).toBe("toggle-maximize");
    expect(
      matchGridChord(keyEv({ code: "KeyZ", shiftKey: true, ctrlKey: true }), {
        platform: "other",
        shell: true,
      }),
    ).toBeNull();

    // During GUI capture, only the rebound gui-capture-toggle matches
    expect(
      matchGridChord(keyEv({ code: "KeyU", shiftKey: true, ctrlKey: true }), {
        guiCaptureActive: true,
        platform: "other",
        shell: true,
      }),
    ).toBeNull();
    expect(
      matchGridChord(keyEv({ code: "KeyY", shiftKey: true, ctrlKey: true }), {
        guiCaptureActive: true,
        platform: "other",
        shell: true,
      }),
    ).toBe("toggle-gui-capture");
  });

  it("supports Escape to restore maximize and ? when not suppressed", () => {
    const bindings = resolveBindings(DEFAULT_BINDINGS, {}, { platform: "other", shell: true });
    expect(matchGridChord(keyEv({ code: "Escape" }), { maximized: true, bindings })).toBe(
      "restore-maximize",
    );
    expect(matchGridChord(keyEv({ code: "Escape" }), { maximized: false, bindings })).toBeNull();
    expect(matchGridChord(keyEv({ code: "Slash", key: "?" }), { bindings })).toBe("show-shortcuts");
    expect(
      matchGridChord(keyEv({ code: "Slash", key: "?" }), { bindings, suppressPlainKey: true }),
    ).toBeNull();
    expect(
      matchGridChord(keyEv({ code: "Digit5", shiftKey: true, ctrlKey: true }), {
        dialogOpen: true,
        bindings,
      }),
    ).toBeNull();
  });
});
