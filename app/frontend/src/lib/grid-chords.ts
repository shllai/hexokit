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

export function matchGridChord(
  e: Pick<KeyboardEvent, "code" | "key" | "altKey" | "shiftKey" | "ctrlKey" | "metaKey">,
  opts: {
    guiCaptureActive?: boolean;
    maximized?: boolean;
    dialogOpen?: boolean;
    suppressPlainKey?: boolean;
  } = {},
): GridChordAction | null {
  // While GUI Keyboard Capture is active, ONLY Shift+Alt+G releases capture;
  // every other keystroke passes straight through to the guest desktop.
  if (opts.guiCaptureActive) {
    if (e.altKey && e.shiftKey && !e.ctrlKey && !e.metaKey && e.code === "KeyG") {
      return "toggle-gui-capture";
    }
    return null;
  }

  if (opts.dialogOpen) {
    return null;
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

  if (e.altKey && e.shiftKey) {
    switch (e.code) {
      case "KeyW":
        return "terminate-surface";
      case "KeyG":
        return "toggle-gui-capture";
      default:
        return null;
    }
  }

  if (!e.altKey && !e.shiftKey && e.code === "Escape" && opts.maximized) {
    return "restore-maximize";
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
