import { MAX_SERVER_NAME_LENGTH, SERVER_NAME_PATTERN } from "@/lib/names";
import { windowIdToUrlSegment } from "@/lib/router-url";

/**
 * Pure TypeScript twin of Go's `app/backend/internal/tabaddr/ref.go`.
 * Parses canonical Grid tab URLs (`<origin>/workspace/{ws}/{tab_id}[#<sfc_id> | #<kind>]`),
 * legacy Grid URLs (`<origin>/grid/{ws}/{tab_id}`, `<origin>/{ws}/{tab_id}`),
 * legacy tmux tab URLs (`<origin>/{server}/{N}[#%P | #<surface> | #web/<n>]`),
 * slash shorthand, and bare addresses, and formats canonical URLs and short
 * addresses with zero DOM/React dependencies.
 */

export type TabRefKind = "url" | "host-short" | "workspace-short" | "bare";

export interface TabRef {
  kind: TabRefKind;
  origin: string;
  host: string;
  server: string;
  windowId: string;
  paneId: string;
  surface: string;
  index: number;
  tabId?: string;
  surfaceId?: string;
  isGrid?: boolean;
}

export const MAX_WEB_TABS = 16;

const SURFACE_KINDS = ["tty", "web", "code", "gui"] as const;
const GRID_SURFACE_KINDS = ["terminal", "webview", "vscode", "gui"] as const;
const HOST_NAME_PATTERN = /^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$/;
const WINDOW_ID_PATTERN = /^@[0-9]+$/;
const PANE_ID_PATTERN = /^%[0-9]+$/;
const ULID_BODY_PATTERN = /^[0-7][0-9A-HJKMNP-TV-Z]{25}$/;
const GRID_WORKSPACE_SLUG_PATTERN = /^[a-z0-9][a-z0-9._-]*$/;
const WHITESPACE_OR_CONTROL = /[\s\x00-\x1f\x7f]/;

export type GridSurfaceKind = (typeof GRID_SURFACE_KINDS)[number];

function isValidServer(server: string): boolean {
  return server.length > 0 && server.length <= MAX_SERVER_NAME_LENGTH && SERVER_NAME_PATTERN.test(server);
}

function isValidHostAlias(host: string): boolean {
  return HOST_NAME_PATTERN.test(host);
}

function isSurfaceKind(value: string): boolean {
  return SURFACE_KINDS.some((s) => s === value);
}

export function isGridSurfaceKind(value: string): value is GridSurfaceKind {
  return GRID_SURFACE_KINDS.some((s) => s === value);
}

export function isValidPrefixedUlid(prefix: "ws_" | "tab_" | "sfc_", value: string): boolean {
  return value.startsWith(prefix) && ULID_BODY_PATTERN.test(value.slice(prefix.length));
}

export function isValidGridWorkspaceSeg(seg: string): boolean {
  if (seg.length === 0 || seg.length > 64 || seg.includes("..")) return false;
  if (isValidPrefixedUlid("ws_", seg)) return true;
  return GRID_WORKSPACE_SLUG_PATTERN.test(seg);
}

function hasAuthorityAtSign(trimmedUrl: string): boolean {
  const schemeSep = trimmedUrl.indexOf("://");
  if (schemeSep < 0) return false;
  const afterScheme = trimmedUrl.slice(schemeSep + 3);
  const slashIdx = afterScheme.search(/[/?#]/);
  const authority = slashIdx >= 0 ? afterScheme.slice(0, slashIdx) : afterScheme;
  return authority.includes("@");
}

/**
 * Strict `http:` / `https:` bare origin normalizer.
 * Trims outer whitespace, rejects embedded whitespace/control characters,
 * embedded userinfo, non-http(s) schemes, missing hostnames, and invalid ports
 * (including `:0`). Lowercases scheme/host, omits default ports (`:80`, `:443`),
 * and preserves IPv6 brackets.
 */
export function normalizeTabOrigin(raw: string): string | null {
  const trimmed = raw.trim();
  if (trimmed === "" || WHITESPACE_OR_CONTROL.test(trimmed)) return null;
  let url: URL;
  try {
    url = new URL(trimmed);
  } catch {
    return null;
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") return null;
  if (url.username !== "" || url.password !== "" || hasAuthorityAtSign(trimmed)) return null;
  if (url.hostname === "") return null;
  if (url.port !== "") {
    const portNum = Number(url.port);
    if (!Number.isInteger(portNum) || portNum < 1 || portNum > 65535) return null;
  }
  return url.origin;
}

export type TabSurfaceKind = (typeof SURFACE_KINDS)[number];

export type TabTargetFragment =
  | { kind: "pane"; paneId: string }
  | { kind: "surface"; surface: TabSurfaceKind; index: number };

function parseSurfaceFragment(
  frag: string,
): { surface: TabSurfaceKind; index: number } | null {
  const segs = frag.split("/");
  if (segs.length === 1) {
    const found = SURFACE_KINDS.find((s) => s === segs[0]);
    if (!found) return null;
    return { surface: found, index: 0 };
  }
  if (segs.length === 2) {
    if (segs[0] !== "web") return null;
    if (!/^[0-9]+$/.test(segs[1])) return null;
    const n = Number(segs[1]);
    if (n < 1 || n > MAX_WEB_TABS) return null;
    return { surface: "web", index: n };
  }
  return null;
}

/**
 * Parse a canonical URL fragment (`#%P`, `#<surface>`, or `#web/<n>`, with or
 * without leading `#`). Returns `null` for empty, unknown, or malformed hashes
 * so unrelated hashes (e.g. `#marker`, `#cron`) pass through untouched.
 */
export function parseTabTargetFragment(rawHash: string): TabTargetFragment | null {
  const frag = rawHash.trim().replace(/^#/, "");
  if (frag === "" || WHITESPACE_OR_CONTROL.test(frag)) return null;
  if (frag.startsWith("%")) {
    return PANE_ID_PATTERN.test(frag) ? { kind: "pane", paneId: frag } : null;
  }
  const parsed = parseSurfaceFragment(frag);
  return parsed ? { kind: "surface", surface: parsed.surface, index: parsed.index } : null;
}

function parseSurfaceFragmentOrGrid(
  frag: string,
): { surface: string; index: number; isGridOnly: boolean } | null {
  const legacy = parseSurfaceFragment(frag);
  if (legacy) return { surface: legacy.surface, index: legacy.index, isGridOnly: false };
  if (frag === "terminal" || frag === "webview" || frag === "vscode") {
    return { surface: frag, index: 0, isGridOnly: true };
  }
  return null;
}

function parseUrlFragmentOrGrid(frag: string): {
  paneId: string;
  surface: string;
  surfaceId: string;
  index: number;
  hasGridFrag: boolean;
} | null {
  if (frag === "" || frag.startsWith("#") || WHITESPACE_OR_CONTROL.test(frag)) return null;
  if (frag.startsWith("%")) {
    if (!PANE_ID_PATTERN.test(frag)) return null;
    return { paneId: frag, surface: "", surfaceId: "", index: 0, hasGridFrag: false };
  }
  if (frag.startsWith("sfc_")) {
    if (!isValidPrefixedUlid("sfc_", frag)) return null;
    return { paneId: "", surface: "", surfaceId: frag, index: 0, hasGridFrag: true };
  }
  const parsed = parseSurfaceFragmentOrGrid(frag);
  if (!parsed) return null;
  return {
    paneId: "",
    surface: parsed.surface,
    surfaceId: "",
    index: parsed.index,
    hasGridFrag: parsed.isGridOnly,
  };
}

function parseUrlRef(trimmed: string): TabRef | null {
  // Split optional `#<frag>` before `new URL()` so literal `%N` pane tokens are
  // not misinterpreted or percent-decoded.
  let baseRaw = trimmed;
  let paneId = "";
  let surface = "";
  let surfaceId = "";
  let index = 0;
  let hasGridFrag = false;
  const hash = trimmed.indexOf("#");
  if (hash >= 0) {
    baseRaw = trimmed.slice(0, hash);
    const parsedFrag = parseUrlFragmentOrGrid(trimmed.slice(hash + 1));
    if (!parsedFrag) return null;
    paneId = parsedFrag.paneId;
    surface = parsedFrag.surface;
    surfaceId = parsedFrag.surfaceId;
    index = parsedFrag.index;
    hasGridFrag = parsedFrag.hasGridFrag;
  }
  if (baseRaw.includes("?")) return null;

  const origin = normalizeTabOrigin(baseRaw);
  if (!origin) return null;

  let url: URL;
  try {
    url = new URL(baseRaw);
  } catch {
    return null;
  }
  if (!url.pathname.startsWith("/")) return null;
  const segs = url.pathname.slice(1).split("/");
  let serverSeg: string;
  let winSeg: string;
  let gridPrefixed = false;
  if (segs.length === 2) {
    if (segs[0] === "" || segs[1] === "") return null;
    serverSeg = segs[0];
    winSeg = segs[1];
  } else if (segs.length === 3) {
    if ((segs[0] !== "workspace" && segs[0] !== "grid") || segs[1] === "" || segs[2] === "") {
      return null;
    }
    serverSeg = segs[1];
    winSeg = segs[2];
    gridPrefixed = true;
  } else {
    return null;
  }

  let server: string;
  let winRaw: string;
  try {
    server = decodeURIComponent(serverSeg);
    winRaw = decodeURIComponent(winSeg);
  } catch {
    return null;
  }

  const host = url.hostname.replace(/^\[|\]$/g, "").toLowerCase();
  if (winRaw.startsWith("tab_") || gridPrefixed) {
    if (!isValidPrefixedUlid("tab_", winRaw) || !isValidGridWorkspaceSeg(server)) return null;
    return {
      kind: "url",
      origin,
      host,
      server,
      windowId: "",
      paneId,
      surface,
      index,
      tabId: winRaw,
      surfaceId,
      isGrid: true,
    };
  }

  if (hasGridFrag) return null;
  if (!isValidServer(server)) return null;

  const windowId = winRaw.startsWith("@") ? winRaw : `@${winRaw}`;
  if (!WINDOW_ID_PATTERN.test(windowId)) return null;

  return {
    kind: "url",
    origin,
    host,
    server,
    windowId,
    paneId,
    surface,
    index,
  };
}

function parseBareSurfaceTail(
  segments: string[],
): { surface: string; index: number } | null {
  if (segments.length === 0 || segments.length > 2) return null;
  const first = segments[0];
  if (segments.length === 1) {
    if (/^[0-9]+$/.test(first)) {
      const n = Number(first);
      if (n < 1 || n > MAX_WEB_TABS) return null;
      return { surface: "web", index: n };
    }
    if (!isSurfaceKind(first)) return null;
    return { surface: first, index: 0 };
  }
  if (first !== "web") return null;
  if (!/^[0-9]+$/.test(segments[1])) return null;
  const n = Number(segments[1]);
  if (n < 1 || n > MAX_WEB_TABS) return null;
  return { surface: "web", index: n };
}

function isPivotSegment(seg: string): boolean {
  return (
    WINDOW_ID_PATTERN.test(seg) ||
    PANE_ID_PATTERN.test(seg) ||
    isValidPrefixedUlid("tab_", seg) ||
    isValidPrefixedUlid("sfc_", seg)
  );
}

function parseShorthandOrBareRef(trimmed: string): TabRef | null {
  let baseRaw = trimmed;
  let fragPane = "";
  let fragSurface = "";
  let fragSurfaceId = "";
  let fragIndex = 0;
  let hasFrag = false;
  const hash = trimmed.indexOf("#");
  if (hash >= 0) {
    baseRaw = trimmed.slice(0, hash);
    if (baseRaw === "") return null;
    const parsedFrag = parseUrlFragmentOrGrid(trimmed.slice(hash + 1));
    if (!parsedFrag) return null;
    fragPane = parsedFrag.paneId;
    fragSurface = parsedFrag.surface;
    fragSurfaceId = parsedFrag.surfaceId;
    fragIndex = parsedFrag.index;
    hasFrag = true;
  }

  const segments = baseRaw.split("/");
  if (segments.some((seg) => seg === "")) return null;

  let pivotIdx = -1;
  let pivotCount = 0;
  for (let i = 0; i < segments.length; i++) {
    if (isPivotSegment(segments[i])) {
      pivotIdx = i;
      pivotCount++;
    }
  }
  if (pivotCount > 1) return null;

  if (pivotCount === 0) {
    if (hasFrag) return null;
    const tail = parseBareSurfaceTail(segments);
    if (!tail) return null;
    return {
      kind: "bare",
      origin: "",
      host: "",
      server: "",
      windowId: "",
      paneId: "",
      surface: tail.surface,
      index: tail.index,
    };
  }

  if (pivotIdx > 2) return null;

  const pivot = segments[pivotIdx];
  const isGridTab = isValidPrefixedUlid("tab_", pivot);
  const isGridSfc = isValidPrefixedUlid("sfc_", pivot);
  const isGridPivot = isGridTab || isGridSfc;

  let kind: TabRefKind;
  let host = "";
  let server = "";
  if (pivotIdx === 0) {
    kind = "bare";
  } else if (pivotIdx === 1) {
    if (isGridPivot ? !isValidGridWorkspaceSeg(segments[0]) : !isValidServer(segments[0])) {
      return null;
    }
    kind = "workspace-short";
    server = segments[0];
  } else {
    if (
      !isValidHostAlias(segments[0]) ||
      (isGridPivot ? !isValidGridWorkspaceSeg(segments[1]) : !isValidServer(segments[1]))
    ) {
      return null;
    }
    kind = "host-short";
    host = segments[0];
    server = segments[1];
  }

  const rest = segments.slice(pivotIdx + 1);
  if (isGridSfc) {
    if (rest.length > 0 || hasFrag) return null;
    return {
      kind,
      origin: "",
      host,
      server,
      windowId: "",
      paneId: "",
      surface: "",
      index: 0,
      tabId: "",
      surfaceId: pivot,
      isGrid: true,
    };
  }

  if (isGridTab) {
    let surface = fragSurface;
    let index = fragIndex;
    let surfaceId = fragSurfaceId;
    if (rest.length > 0) {
      if (hasFrag) return null;
      const tailRaw = rest.join("/");
      if (isValidPrefixedUlid("sfc_", tailRaw)) {
        surfaceId = tailRaw;
      } else {
        const parsedTail = parseSurfaceFragmentOrGrid(tailRaw);
        if (!parsedTail) return null;
        surface = parsedTail.surface;
        index = parsedTail.index;
      }
    }
    return {
      kind,
      origin: "",
      host,
      server,
      windowId: "",
      paneId: fragPane,
      surface,
      index,
      tabId: pivot,
      surfaceId,
      isGrid: true,
    };
  }

  if (hasFrag) return null;

  if (PANE_ID_PATTERN.test(pivot)) {
    if (rest.length > 0) return null;
    return {
      kind,
      origin: "",
      host,
      server,
      windowId: "",
      paneId: pivot,
      surface: "",
      index: 0,
    };
  }

  let surface = "";
  let index = 0;
  if (rest.length > 0) {
    // After `@N`, a bare integer like `@12/3` is invalid; require `@N/web/3`.
    if (/^[0-9]+$/.test(rest[0])) return null;
    const tail = parseBareSurfaceTail(rest);
    if (!tail) return null;
    surface = tail.surface;
    index = tail.index;
  }

  return {
    kind,
    origin: "",
    host,
    server,
    windowId: pivot,
    paneId: "",
    surface,
    index,
  };
}

/**
 * Parse a canonical tab URL, `[host/]{server}/(@N|%N)[/<surface>[/<n>]]`, or
 * bare tab/surface reference. Trims outer whitespace for clipboard paste;
 * rejects empty strings and embedded whitespace/control characters.
 */
export function parseTabRef(raw: string): TabRef | null {
  const trimmed = raw.trim();
  if (trimmed === "" || WHITESPACE_OR_CONTROL.test(trimmed)) return null;

  const lower = trimmed.toLowerCase();
  if (lower.startsWith("http://") || lower.startsWith("https://")) {
    return parseUrlRef(trimmed);
  }
  if (trimmed.includes("://")) return null;
  return parseShorthandOrBareRef(trimmed);
}

/**
 * Build `<origin>/<server>/<N>[#<paneId> | #<surface>[/<n>]]` choosing non-empty
 * `canonicalUrl` first, else `windowOrigin`. Returns `null` when origin, server,
 * windowId, or optional fragment options are invalid (or paneId + surface both set).
 */
export function buildCanonicalTabUrl(opts: {
  canonicalUrl?: string | null;
  windowOrigin?: string | null;
  server: string;
  windowId: string;
  paneId?: string | null;
  surface?: string | null;
  index?: number | null;
}): string | null {
  const rawOrigin =
    opts.canonicalUrl && opts.canonicalUrl.trim() !== ""
      ? opts.canonicalUrl
      : (opts.windowOrigin ?? "");
  const origin = normalizeTabOrigin(rawOrigin);
  if (!origin) return null;
  if (!isValidServer(opts.server)) return null;
  if (!WINDOW_ID_PATTERN.test(opts.windowId)) return null;

  const pane = opts.paneId?.trim() ?? "";
  const surface = opts.surface?.trim() ?? "";
  const index = opts.index ?? 0;
  if (pane !== "" && surface !== "") return null;
  if (surface === "" && index !== 0) return null;

  let out = `${origin}/${opts.server}/${windowIdToUrlSegment(opts.windowId)}`;
  if (pane !== "") {
    if (!PANE_ID_PATTERN.test(pane)) return null;
    out += `#${pane}`;
  } else if (surface !== "") {
    if (!isSurfaceKind(surface)) return null;
    if (index !== 0) {
      if (surface !== "web" || !Number.isInteger(index) || index < 1 || index > MAX_WEB_TABS) {
        return null;
      }
      out += `#${surface}/${index}`;
    } else {
      out += `#${surface}`;
    }
  }
  return out;
}

/**
 * Format `[<hostName>/]<server>/<@N[/<surface>[/<n>]] | %P>`, omitting
 * `<hostName>/` when empty or whitespace. Prefers `paneId` when non-empty,
 * otherwise `windowId` (with optional `surface` / `index`).
 */
export function buildShortTabAddr(opts: {
  hostName?: string | null;
  server: string;
  windowId: string;
  paneId?: string | null;
  surface?: string | null;
  index?: number | null;
}): string {
  const pane = opts.paneId?.trim() ?? "";
  let target = pane;
  if (target === "") {
    target = opts.windowId;
    const surface = opts.surface?.trim() ?? "";
    const index = opts.index ?? 0;
    if (surface !== "") {
      target += index > 0 ? `/${surface}/${index}` : `/${surface}`;
    }
  }
  const host = opts.hostName?.trim() ?? "";
  return host !== "" ? `${host}/${opts.server}/${target}` : `${opts.server}/${target}`;
}

/** Return the raw fragment string (without leading `#`) for a ref/target, or `""`. */
export function tabRefFragment(ref: {
  surfaceId?: string | null;
  paneId?: string | null;
  surface?: string | null;
  index?: number | null;
}): string {
  const surfaceId = ref.surfaceId?.trim() ?? "";
  if (surfaceId !== "") return surfaceId;
  const pane = ref.paneId?.trim() ?? "";
  if (pane !== "") return pane;
  const surface = ref.surface?.trim() ?? "";
  if (surface === "") return "";
  const index = ref.index ?? 0;
  return index > 0 ? `${surface}/${index}` : surface;
}

/** Canonical SPA route path `/${server}/${N}[#<fragment>]` for a `(server, windowId)` pair. */
export function tabRoutePath(
  server: string,
  windowId: string,
  fragment?: string | null,
): string {
  const base = `/${server}/${windowIdToUrlSegment(windowId)}`;
  const frag = fragment?.trim().replace(/^#/, "") ?? "";
  return frag !== "" ? `${base}#${frag}` : base;
}

/**
 * Build `<origin>/workspace/{ws}/{tab_id}[#<surface_id> | #<kind>]` choosing
 * non-empty `canonicalUrl` first, else `windowOrigin`. Returns `null` when
 * origin, workspace, tabId, or optional fragment options are invalid.
 */
export function buildCanonicalGridUrl(opts: {
  canonicalUrl?: string | null;
  windowOrigin?: string | null;
  workspace: string;
  tabId: string;
  surfaceId?: string | null;
  surface?: string | null;
}): string | null {
  const rawOrigin =
    opts.canonicalUrl && opts.canonicalUrl.trim() !== ""
      ? opts.canonicalUrl
      : (opts.windowOrigin ?? "");
  const origin = normalizeTabOrigin(rawOrigin);
  if (!origin) return null;
  if (!isValidGridWorkspaceSeg(opts.workspace)) return null;
  if (!isValidPrefixedUlid("tab_", opts.tabId)) return null;

  const surfaceId = opts.surfaceId?.trim() ?? "";
  const surface = opts.surface?.trim() ?? "";
  if (surfaceId !== "" && surface !== "") return null;

  let out = `${origin}/workspace/${opts.workspace}/${opts.tabId}`;
  if (surfaceId !== "") {
    if (!isValidPrefixedUlid("sfc_", surfaceId)) return null;
    out += `#${surfaceId}`;
  } else if (surface !== "") {
    if (!isGridSurfaceKind(surface)) return null;
    out += `#${surface}`;
  }
  return out;
}

/**
 * Format `[<hostName>/]<workspace>/<tabId>[#<surfaceId | surface>]`, omitting
 * `<hostName>/` when empty or whitespace.
 */
export function buildShortGridAddr(opts: {
  hostName?: string | null;
  workspace: string;
  tabId: string;
  surfaceId?: string | null;
  surface?: string | null;
}): string {
  const surfaceId = opts.surfaceId?.trim() ?? "";
  const surface = opts.surface?.trim() ?? "";
  const frag = surfaceId !== "" ? surfaceId : surface;
  const target = frag !== "" ? `${opts.tabId}#${frag}` : opts.tabId;
  const host = opts.hostName?.trim() ?? "";
  return host !== "" ? `${host}/${opts.workspace}/${target}` : `${opts.workspace}/${target}`;
}

/** Canonical Grid SPA route path `/workspace/{ws}[/{tab_id}][#<fragment>]`. */
export function gridRoutePath(
  workspace: string,
  tabId?: string | null,
  fragment?: string | null,
): string {
  const base = tabId ? `/workspace/${workspace}/${tabId}` : `/workspace/${workspace}`;
  const frag = fragment?.trim().replace(/^#/, "") ?? "";
  return frag !== "" ? `${base}#${frag}` : base;
}
