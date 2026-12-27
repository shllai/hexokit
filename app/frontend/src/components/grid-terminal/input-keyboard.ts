import {
  KeyModifier,
  MAX_PASTE_LEN,
  MAX_TEXT_INPUT_LEN,
  TerminalMode,
  type KeyEventKind,
} from "@/lib/hexomux/types";

export type KeyboardPlatform = "mac" | "other";

export interface KeyboardInputTarget {
  inputText(text: string): void;
  inputKey(key: string, modifiers: number, kind: KeyEventKind): void;
}

export interface KeyboardActionCallbacks {
  hasSelection: () => boolean;
  onCopySelection: () => void;
  onPasteRequest?: () => void;
  onOpenFind: () => void;
  onScrollPages: (pages: number) => void;
  onScrollToTop: () => void;
  onScrollToBottom: () => void;
  shouldYieldToAppChord?: (e: KeyboardEvent) => boolean;
}

const SPECIAL_KEY_MAP: Record<string, string> = {
  Enter: "Enter",
  Tab: "Tab",
  Backspace: "Backspace",
  Escape: "Escape",
  ArrowUp: "Up",
  ArrowDown: "Down",
  ArrowLeft: "Left",
  ArrowRight: "Right",
  Home: "Home",
  End: "End",
  PageUp: "PageUp",
  PageDown: "PageDown",
  Insert: "Insert",
  Delete: "Delete",
};

const utf8Encoder = new TextEncoder();
const utf8Decoder = new TextDecoder("utf-8", { fatal: true });

export function extractKeyboardModifiers(
  e: Pick<KeyboardEvent, "shiftKey" | "altKey" | "ctrlKey" | "metaKey" | "getModifierState">,
  platform: KeyboardPlatform,
): number {
  let mods = KeyModifier.None;
  if (e.shiftKey) mods |= KeyModifier.Shift;
  if (e.altKey) mods |= KeyModifier.Alt;
  if (e.ctrlKey) mods |= KeyModifier.Ctrl;
  if (e.metaKey) {
    mods |= platform === "mac" ? KeyModifier.Super : KeyModifier.Meta;
  }
  if (typeof e.getModifierState === "function") {
    if (e.getModifierState("CapsLock")) mods |= KeyModifier.CapsLock;
    if (e.getModifierState("NumLock")) mods |= KeyModifier.NumLock;
  }
  return mods;
}

function mapCodeToBaseChar(code: string, shiftKey: boolean): string | null {
  if (code.startsWith("Key") && code.length === 4) {
    const ch = code.slice(3);
    return shiftKey ? ch.toUpperCase() : ch.toLowerCase();
  }
  if (code.startsWith("Digit") && code.length === 6) {
    return code.slice(5);
  }
  switch (code) {
    case "Space":
      return " ";
    case "Minus":
      return shiftKey ? "_" : "-";
    case "Equal":
      return shiftKey ? "+" : "=";
    case "BracketLeft":
      return shiftKey ? "{" : "[";
    case "BracketRight":
      return shiftKey ? "}" : "]";
    case "Backslash":
      return shiftKey ? "|" : "\\";
    case "Semicolon":
      return shiftKey ? ":" : ";";
    case "Quote":
      return shiftKey ? '"' : "'";
    case "Comma":
      return shiftKey ? "<" : ",";
    case "Period":
      return shiftKey ? ">" : ".";
    case "Slash":
      return shiftKey ? "?" : "/";
    case "Backquote":
      return shiftKey ? "~" : "`";
    default:
      return null;
  }
}

export function resolveWireKeyCode(
  e: Pick<KeyboardEvent, "key" | "code" | "shiftKey" | "altKey" | "ctrlKey" | "metaKey">,
  platform: KeyboardPlatform,
  macOptionIsMeta = true,
): string | null {
  const mappedSpecial = SPECIAL_KEY_MAP[e.key];
  if (mappedSpecial) return mappedSpecial;

  if (/^F([1-9]|[12][0-9]|3[0-5])$/.test(e.key)) {
    return e.key;
  }

  // Ctrl+Space or Ctrl+@ -> Null
  if (e.ctrlKey && !e.altKey && !e.metaKey && (e.code === "Space" || e.key === "@" || e.key === "\x00")) {
    return "Null";
  }

  // On macOS with Option as Meta, e.key carries the composed glyph (e.g. Option+P -> 'π').
  // Recover the physical ASCII base character from e.code so Meta+key reaches the PTY cleanly.
  if (platform === "mac" && macOptionIsMeta && e.altKey && !e.metaKey) {
    const base = mapCodeToBaseChar(e.code, e.shiftKey);
    if (base) return base;
  }

  const runes = Array.from(e.key);
  if (runes.length === 1) {
    return runes[0];
  }

  // Fallback for modified keys where e.key might be dead/unidentified
  return mapCodeToBaseChar(e.code, e.shiftKey);
}

/**
 * Split UTF-8 text into chunks strictly <= maxBytes on valid UTF-8 codepoint boundaries.
 */
export function chunkUtf8Text(text: string, maxBytes = MAX_TEXT_INPUT_LEN): string[] {
  if (!text) return [];
  const encoded = utf8Encoder.encode(text);
  if (encoded.byteLength <= maxBytes) {
    return [text];
  }

  const chunks: string[] = [];
  let start = 0;
  while (start < encoded.byteLength) {
    let end = Math.min(encoded.byteLength, start + maxBytes);
    if (end < encoded.byteLength) {
      // Walk backward past any UTF-8 continuation bytes (10xxxxxx)
      while (end > start && (encoded[end] & 0xc0) === 0x80) {
        end--;
      }
      if (end === start) {
        // Fallback if maxBytes < 4 (degenerate test case): advance at least 1 codepoint
        end = Math.min(encoded.byteLength, start + 1);
        while (end < encoded.byteLength && (encoded[end] & 0xc0) === 0x80) {
          end++;
        }
      }
    }
    chunks.push(utf8Decoder.decode(encoded.subarray(start, end)));
    start = end;
  }
  return chunks;
}

export function chunkPastePayloads(
  text: string,
  maxBytes = MAX_PASTE_LEN,
): Array<{ data: string; encoding: "utf8" }> {
  return chunkUtf8Text(text, maxBytes).map((data) => ({ data, encoding: "utf8" as const }));
}

export function handleGridTerminalKeyDown(
  e: KeyboardEvent,
  opts: {
    modes: number;
    platform: KeyboardPlatform;
    macOptionIsMeta?: boolean;
    isOwner: boolean;
    target: KeyboardInputTarget;
    actions: KeyboardActionCallbacks;
  },
): boolean {
  // Never process IME composition keydowns
  if (e.isComposing || e.keyCode === 229) {
    return false;
  }

  // Yield to global HexoKit app chords (Cmd+K, workspace navigation, etc.)
  if (opts.actions.shouldYieldToAppChord?.(e)) {
    return false;
  }

  const isMac = opts.platform === "mac";
  const isPureModOnly =
    e.key === "Shift" ||
    e.key === "Control" ||
    e.key === "Alt" ||
    e.key === "Meta" ||
    e.key === "CapsLock" ||
    e.key === "NumLock";
  if (isPureModOnly) {
    return false;
  }

  // Local Find shortcut: Cmd+F on Mac, Ctrl+Shift+F on Linux/Win
  if (
    e.code === "KeyF" &&
    ((isMac && e.metaKey && !e.ctrlKey && !e.altKey) ||
      (!isMac && e.ctrlKey && e.shiftKey && !e.altKey && !e.metaKey))
  ) {
    e.preventDefault();
    opts.actions.onOpenFind();
    return true;
  }

  // Local Copy shortcut: Cmd+C (Mac), Ctrl+Shift+C (Linux/Win), or Ctrl+C when selection exists
  const wantsCopy =
    e.code === "KeyC" &&
    ((isMac && e.metaKey && !e.ctrlKey && !e.altKey && opts.actions.hasSelection()) ||
      (!isMac && e.ctrlKey && e.shiftKey && !e.altKey && !e.metaKey) ||
      (!isMac && e.ctrlKey && !e.shiftKey && !e.altKey && !e.metaKey && opts.actions.hasSelection()));
  if (wantsCopy) {
    e.preventDefault();
    opts.actions.onCopySelection();
    return true;
  }

  // Scrollback navigation shortcuts (Shift+PageUp/PageDown/Home/End)
  if (e.shiftKey && !e.ctrlKey && !e.altKey && !e.metaKey) {
    if (e.key === "PageUp") {
      e.preventDefault();
      opts.actions.onScrollPages(1);
      return true;
    }
    if (e.key === "PageDown") {
      e.preventDefault();
      opts.actions.onScrollPages(-1);
      return true;
    }
    if (e.key === "Home") {
      e.preventDefault();
      opts.actions.onScrollToTop();
      return true;
    }
    if (e.key === "End") {
      e.preventDefault();
      opts.actions.onScrollToBottom();
      return true;
    }
  }

  // Allow browser paste shortcut to trigger native paste event unless handled explicitly
  if (
    e.code === "KeyV" &&
    ((isMac && e.metaKey && !e.ctrlKey && !e.altKey) ||
      (!isMac && e.ctrlKey && e.shiftKey && !e.altKey && !e.metaKey))
  ) {
    if (opts.actions.onPasteRequest) {
      e.preventDefault();
      opts.actions.onPasteRequest();
      return true;
    }
    return false;
  }

  if (!opts.isOwner) {
    return false;
  }

  const macOptMeta = opts.macOptionIsMeta ?? true;
  const kittyActive = (opts.modes & TerminalMode.KittyKeyboardActive) !== 0;
  const hasNonShiftMods = e.ctrlKey || e.altKey || e.metaKey;
  const isPrintable = Array.from(e.key).length === 1 && !SPECIAL_KEY_MAP[e.key];

  // Unmodified (or Shift-only) printable characters when Kitty keyboard is inactive
  if (!kittyActive && !hasNonShiftMods && isPrintable) {
    e.preventDefault();
    opts.actions.onScrollToBottom();
    for (const chunk of chunkUtf8Text(e.key, MAX_TEXT_INPUT_LEN)) {
      opts.target.inputText(chunk);
    }
    return true;
  }

  const wireKey = resolveWireKeyCode(e, opts.platform, macOptMeta);
  if (!wireKey) {
    return false;
  }

  e.preventDefault();
  opts.actions.onScrollToBottom();
  const mods = extractKeyboardModifiers(e, opts.platform);
  const kind: KeyEventKind = e.repeat ? "repeat" : "press";
  opts.target.inputKey(wireKey, mods, kind);
  return true;
}

export function handleGridTerminalKeyUp(
  e: KeyboardEvent,
  opts: {
    modes: number;
    platform: KeyboardPlatform;
    macOptionIsMeta?: boolean;
    isOwner: boolean;
    target: KeyboardInputTarget;
  },
): boolean {
  if (!opts.isOwner) return false;
  if ((opts.modes & TerminalMode.KittyKeyboardActive) === 0) return false;
  if (e.isComposing || e.keyCode === 229) return false;

  const wireKey = resolveWireKeyCode(e, opts.platform, opts.macOptionIsMeta ?? true);
  if (!wireKey) return false;

  const mods = extractKeyboardModifiers(e, opts.platform);
  opts.target.inputKey(wireKey, mods, "release");
  return true;
}
