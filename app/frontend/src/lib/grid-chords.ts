import {
  DEFAULT_BINDINGS,
  detectPlatform,
  findMatches,
  readStoredOverrides,
  resolveBindings,
  type BindingPlatform,
  type EffectiveBinding,
} from "@/lib/keybindings";
import { isShell } from "@/lib/shell";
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

export const GRID_ACTION_TO_BINDING_ID: Record<GridChordAction, string | null> = {
  "focus-prev-stack": "grid-focus-prev-stack",
  "focus-next-stack": "grid-focus-next-stack",
  "prev-surface": "grid-prev-surface",
  "next-surface": "grid-next-surface",
  "prev-tab": "window-prev",
  "next-tab": "window-next",
  "toggle-maximize": "grid-toggle-maximize",
  "restore-maximize": null,
  "smart-close-surface": "kill-window",
  "terminate-surface": "grid-terminate-surface",
  "new-tab": "create-window",
  "toggle-sidebar": "sidebar-toggle",
  "toggle-gui-capture": "gui-capture-toggle",
  "show-shortcuts": "shortcuts-overlay",
};

const BINDING_ID_TO_GRID_ACTION = new Map<string, GridChordAction>(
  (Object.entries(GRID_ACTION_TO_BINDING_ID) as Array<[GridChordAction, string | null]>)
    .filter((entry): entry is [GridChordAction, string] => entry[1] !== null)
    .map(([action, bindingId]) => [bindingId, action]),
);

export function matchGridChord(
  e: Pick<KeyboardEvent, "code" | "key" | "altKey" | "shiftKey" | "ctrlKey" | "metaKey">,
  opts: {
    guiCaptureActive?: boolean;
    maximized?: boolean;
    dialogOpen?: boolean;
    suppressPlainKey?: boolean;
    bindings?: readonly EffectiveBinding[];
    platform?: BindingPlatform;
    shell?: boolean;
  } = {},
): GridChordAction | null {
  const platform = opts.platform ?? detectPlatform();
  const bindings =
    opts.bindings ??
    resolveBindings(DEFAULT_BINDINGS, readStoredOverrides(), {
      platform,
      shell: opts.shell ?? isShell(),
    });

  // While GUI Keyboard Capture is active, ONLY the effective gui-capture-toggle
  // binding releases capture; every other keystroke passes through to the guest.
  if (opts.guiCaptureActive) {
    const captureMatch = findMatches(e, bindings, platform).find(
      (b) => b.actionId === "gui-capture-toggle",
    );
    return captureMatch ? "toggle-gui-capture" : null;
  }

  if (opts.dialogOpen) {
    return null;
  }

  for (const match of findMatches(e, bindings, platform)) {
    if (!match.ignoreInputs && opts.suppressPlainKey) continue;
    const mapped = BINDING_ID_TO_GRID_ACTION.get(match.actionId);
    if (mapped) return mapped;
  }

  if (
    !e.altKey &&
    !e.shiftKey &&
    !e.ctrlKey &&
    !e.metaKey &&
    e.code === "Escape" &&
    opts.maximized
  ) {
    return "restore-maximize";
  }

  if (
    !e.altKey &&
    !e.ctrlKey &&
    !e.metaKey &&
    e.key === "?" &&
    !opts.suppressPlainKey
  ) {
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
