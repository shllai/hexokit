import { dispatchTerminalLink } from "@/lib/terminal-links";
import { MAX_HYPERLINK_URI_LEN } from "./types";

export type SafeUrlResult =
  | {
      safe: true;
      normalizedUrl: string;
      protocol: "http:" | "https:" | "mailto:";
    }
  | {
      safe: false;
      reason: string;
    };

// eslint-disable-next-line no-control-regex
const CONTROL_CHAR_RE = /[\u0000-\u001f\u007f]/;
const ALLOWED_SCHEMES = new Set(["http:", "https:", "mailto:"]);

export function validateSafeTerminalUrl(rawUri: string): SafeUrlResult {
  if (typeof rawUri !== "string") {
    return { safe: false, reason: "URI is not a string" };
  }
  const trimmed = rawUri.trim();
  if (trimmed.length === 0) {
    return { safe: false, reason: "Empty URI" };
  }
  if (trimmed.length > MAX_HYPERLINK_URI_LEN) {
    return { safe: false, reason: "URI exceeds maximum length" };
  }
  if (CONTROL_CHAR_RE.test(rawUri)) {
    return { safe: false, reason: "URI contains control characters" };
  }
  if (
    trimmed.startsWith("//") ||
    trimmed.startsWith("\\\\") ||
    trimmed.startsWith("/\\") ||
    trimmed.startsWith("\\/")
  ) {
    return { safe: false, reason: "Protocol-relative URI is blocked" };
  }
  // Reject backslashes in authority/scheme prefix (e.g. "http:\\\\evil.com")
  const schemeColon = trimmed.indexOf(":");
  if (schemeColon === -1) {
    return { safe: false, reason: "URI must include an explicit safe scheme" };
  }
  const rawScheme = trimmed.slice(0, schemeColon + 1).toLowerCase();
  if (!ALLOWED_SCHEMES.has(rawScheme)) {
    return { safe: false, reason: `Blocked URI scheme "${rawScheme}"` };
  }
  if (rawScheme !== "mailto:" && trimmed.slice(schemeColon + 1, schemeColon + 3) !== "//") {
    return { safe: false, reason: "Malformed HTTP(S) authority" };
  }

  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return { safe: false, reason: "Malformed URI" };
  }

  if (!ALLOWED_SCHEMES.has(parsed.protocol)) {
    return { safe: false, reason: `Blocked URI scheme "${parsed.protocol}"` };
  }

  if (parsed.protocol === "http:" || parsed.protocol === "https:") {
    if (!parsed.hostname) {
      return { safe: false, reason: "HTTP(S) URI missing hostname" };
    }
  } else if (parsed.protocol === "mailto:") {
    if (!parsed.pathname || parsed.pathname.trim().length === 0) {
      return { safe: false, reason: "mailto URI missing recipient" };
    }
  }

  return {
    safe: true,
    normalizedUrl: parsed.href,
    protocol: parsed.protocol as "http:" | "https:" | "mailto:",
  };
}

export function openSafeTerminalUrl(
  rawUri: string,
  opts?: { server?: string; windowId?: string; mode?: "internal" | "external" },
): boolean {
  const res = validateSafeTerminalUrl(rawUri);
  if (!res.safe) return false;
  const mode = res.protocol === "mailto:" ? "external" : (opts?.mode ?? "external");
  dispatchTerminalLink({
    kind: "url",
    uri: res.normalizedUrl,
    mode,
    server: opts?.server ?? "",
    windowId: opts?.windowId ?? "",
  });
  return true;
}
