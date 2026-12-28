import {
  isValidGridWorkspaceSeg,
  parseTabRef,
  tabRefFragment,
} from "@/lib/tab-ref";
import type { SurfaceKind } from "@/types/grid";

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

/**
 * Map a Grid surface-kind URL fragment (`terminal|webview|vscode|gui` or legacy
 * aliases `tty|web|code`, with or without leading `#`) to a `SurfaceKind`.
 */
export function parseGridSurfaceKindFragment(raw: string): SurfaceKind | null {
  const frag = raw.replace(/^#/, "");
  switch (frag) {
    case "terminal":
    case "tty":
      return "terminal";
    case "webview":
    case "web":
      return "webview";
    case "vscode":
    case "code":
      return "vscode";
    case "gui":
      return "gui";
    default:
      return null;
  }
}

const GRID_PREFIXED_WORKSPACE_ONLY_RE =
  /^(?:https?:\/\/[^/]+)?\/(?:workspace|grid)\/([^/?#]+)\/?$/;

const GRID_PREFIXED_PATH_RE =
  /^\/(?:workspace|grid)\/([^/?#]+)\/(tab_[^/?#]+)(?:#([^?#]+))?\/?$/;

/**
 * Parse a Grid canonical or legacy reference (`/workspace/{ws}[/{tab_id}][#<frag>]`,
 * `/grid/{ws}[/{tab_id}][#<frag>]`, or `{ws}/{tab_id}[#<frag>]`, with or without
 * an `http(s)://origin`) by delegating tab-bearing refs to `parseTabRef`.
 */
export function parseGridCanonicalRef(raw: string): ParsedGridRef | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;

  const ref = parseTabRef(trimmed);
  if (ref?.isGrid && ref.server && ref.tabId) {
    const frag = tabRefFragment(ref);
    return {
      workspace: ref.server,
      tab: ref.tabId,
      fragment: frag || undefined,
    };
  }

  // Root-relative `/workspace/{ws}/{tab_id}[#<frag>]` or `/grid/{ws}/{tab_id}[#<frag>]`
  const relTabMatch = trimmed.match(GRID_PREFIXED_PATH_RE);
  if (relTabMatch) {
    const parsedRel = parseTabRef(`http://localhost${trimmed.replace(/\/+$/, "")}`);
    if (parsedRel?.isGrid && parsedRel.server && parsedRel.tabId) {
      const frag = tabRefFragment(parsedRel);
      return {
        workspace: parsedRel.server,
        tab: parsedRel.tabId,
        fragment: frag || undefined,
      };
    }
  }

  // Workspace-only `/workspace/{ws}` or `/grid/{ws}` (with optional origin)
  const wsOnly = trimmed.match(GRID_PREFIXED_WORKSPACE_ONLY_RE);
  if (wsOnly && isValidGridWorkspaceSeg(wsOnly[1])) {
    return { workspace: wsOnly[1] };
  }

  return null;
}
