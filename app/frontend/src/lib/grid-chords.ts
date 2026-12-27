import { shouldSuppressChord } from "@/lib/keybindings";

export type GridChordAction =
  | "focus-prev-stack"
  | "focus-next-stack"
  | "prev-surface"
  | "next-surface"
  | "prev-tab"
  | "next-tab"
  | "toggle-maximize"
  | "restore-maximize"
  | "smart-close-surface"
  | "terminate-surface"
  | "new-tab"
  | "toggle-sidebar"
  | "toggle-gui-capture"
  | "show-shortcuts";

export function isGuiCaptureReleaseChord(
  e: Pick<KeyboardEvent, "code" | "altKey" | "shiftKey" | "ctrlKey" | "metaKey">,
): boolean {
  if (!e.shiftKey || e.code !== "KeyG") return false;
  const primaryMods = Number(e.altKey) + Number(e.metaKey) + Number(e.ctrlKey);
  return primaryMods === 1;
}

export function isGridNonTerminalTextInput(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  if (
    target.dataset.testid === "grid-ime-input" ||
    target.closest("[data-testid^='grid-terminal-']") !== null
  ) {
    return false;
  }
  return shouldSuppressChord(target);
}

export function matchGridChord(
  e: Pick<KeyboardEvent, "code" | "key" | "altKey" | "shiftKey" | "ctrlKey" | "metaKey">,
  opts: {
    guiCaptureActive?: boolean;
    guiActive?: boolean;
    maximized?: boolean;
    dialogOpen?: boolean;
    suppressPlainKey?: boolean;
    suppressInputChords?: boolean;
  } = {},
): GridChordAction | null {
  // While GUI Keyboard Capture is active, ONLY Shift+Alt+G / Shift+Meta+G /
  // Shift+Ctrl+G releases capture; all other keys pass through to the guest.
  if (opts.guiCaptureActive) {
    return isGuiCaptureReleaseChord(e) ? "toggle-gui-capture" : null;
  }

  if (opts.dialogOpen) {
    return null;
  }

  // Allow Escape to restore a maximized stack even from an ordinary input.
  if (!e.altKey && !e.shiftKey && !e.ctrlKey && !e.metaKey && e.code === "Escape" && opts.maximized) {
    return "restore-maximize";
  }

  // Suppress all Grid chords (including Alt+*) inside non-terminal text inputs
  // such as Webview address bars and sidebar rename fields.
  if (opts.suppressInputChords) {
    return null;
  }

  if ((opts.guiActive || e.altKey) && isGuiCaptureReleaseChord(e)) {
    return "toggle-gui-capture";
  }

  if (e.ctrlKey || e.metaKey) {
    return null;
  }

  if (e.altKey && !e.shiftKey) {
    switch (e.code) {
      case "ArrowLeft":
        return "focus-prev-stack";
      case "ArrowRight":
        return "focus-next-stack";
      case "BracketLeft":
        return "prev-surface";
      case "BracketRight":
        return "next-surface";
      case "ArrowUp":
        return "prev-tab";
      case "ArrowDown":
        return "next-tab";
      case "KeyM":
        return "toggle-maximize";
      case "KeyW":
        return "smart-close-surface";
      case "KeyN":
        return "new-tab";
      case "KeyB":
        return "toggle-sidebar";
      default:
        return null;
    }
  }

  if (e.altKey && e.shiftKey && e.code === "KeyW") {
    return "terminate-surface";
  }

  if (!e.altKey && e.key === "?" && !opts.suppressPlainKey) {
    return "show-shortcuts";
  }

  return null;
}

export interface ParsedGridRef {
  workspace: string;
  tab?: string;
  fragment?: string;
}

const GRID_ROUTE_RE =
  /^(?:https?:\/\/[^/]+)?\/grid\/([a-z0-9][a-z0-9._-]{0,63}|ws_[0-9A-Za-z]{26})(?:\/(tab_[0-9A-Za-z]{26}))?(?:#(sfc_[0-9A-Za-z]{26}|[A-Za-z0-9/_%-]+))?\/?$/;

const GRID_CANONICAL_RE =
  /^(?:https?:\/\/[^/]+\/)?([a-z0-9][a-z0-9._-]{0,63}|ws_[0-9A-Za-z]{26})\/(tab_[0-9A-Za-z]{26})(?:#(sfc_[0-9A-Za-z]{26}|[A-Za-z0-9/_%-]+))?\/?$/;

export function parseGridCanonicalRef(raw: string): ParsedGridRef | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;

  const gridMatch = trimmed.match(GRID_ROUTE_RE);
  if (gridMatch) {
    return {
      workspace: gridMatch[1],
      tab: gridMatch[2],
      fragment: gridMatch[3],
    };
  }

  const canonicalMatch = trimmed.match(GRID_CANONICAL_RE);
  if (canonicalMatch) {
    return {
      workspace: canonicalMatch[1],
      tab: canonicalMatch[2],
      fragment: canonicalMatch[3],
    };
  }

  return null;
}
