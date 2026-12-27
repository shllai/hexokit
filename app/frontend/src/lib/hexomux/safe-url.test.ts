import { describe, expect, it, vi } from "vitest";
import { openSafeTerminalUrl, validateSafeTerminalUrl } from "./safe-url";

describe("validateSafeTerminalUrl", () => {
  it("allows http, https, and mailto URLs", () => {
    expect(validateSafeTerminalUrl("https://example.com/path?a=1#frag")).toMatchObject({
      safe: true,
      protocol: "https:",
    });
    expect(validateSafeTerminalUrl("http://localhost:3000/test")).toMatchObject({
      safe: true,
      protocol: "http:",
    });
    expect(validateSafeTerminalUrl("mailto:team@example.com")).toMatchObject({
      safe: true,
      protocol: "mailto:",
    });
  });

  it("strictly blocks javascript, data, file, vbscript, blob, protocol-relative, and control chars", () => {
    const unsafe = [
      "javascript:alert(1)",
      "JAVASCRIPT:alert(1)",
      "java\tscript:alert(1)",
      "data:text/html,<script>alert(1)</script>",
      "vbscript:msgbox(1)",
      "file:///etc/passwd",
      "blob:https://example.com/123",
      "//evil.example.com/phish",
      "/\\evil.example.com",
      "https://example.com/\nEvil",
      "https:evil.com",
      "",
    ];
    for (const u of unsafe) {
      expect(validateSafeTerminalUrl(u).safe, `expected unsafe: ${u}`).toBe(false);
    }
  });

  it("refuses to dispatch or open unsafe URLs in openSafeTerminalUrl", () => {
    const openSpy = vi.spyOn(window, "open").mockImplementation(() => null);
    expect(openSafeTerminalUrl("javascript:alert(1)")).toBe(false);
    expect(openSpy).not.toHaveBeenCalled();

    expect(openSafeTerminalUrl("https://example.com")).toBe(true);
    expect(openSpy).toHaveBeenCalledWith(
      "https://example.com/",
      "_blank",
      "noopener,noreferrer",
    );
    openSpy.mockRestore();
  });
});
