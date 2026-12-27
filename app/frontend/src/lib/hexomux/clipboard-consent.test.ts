import { describe, expect, it, vi } from "vitest";
import { ClipboardConsentController } from "./clipboard-consent";

function toB64(text: string): string {
  return btoa(String.fromCharCode(...new TextEncoder().encode(text)));
}

describe("ClipboardConsentController", () => {
  it("defaults to ask policy and never writes clipboard silently", async () => {
    const copyFn = vi.fn(async () => true);
    const ctl = new ClipboardConsentController({ copyFn });
    expect(ctl.currentPolicy).toBe("ask");

    const status = await ctl.handleClipboardSet("clipboard", toB64("secret-token"));
    expect(status).toBe("pending");
    expect(copyFn).not.toHaveBeenCalled();
    expect(ctl.pendingRequest?.byteLength).toBe(12);
    expect(ctl.pendingRequest?.preview).toBe("secret-token");

    // Deny clears pending without copying
    ctl.deny();
    expect(ctl.pendingRequest).toBeNull();
    expect(copyFn).not.toHaveBeenCalled();
  });

  it("supports Allow once and Always allow transitions", async () => {
    const copyFn = vi.fn(async () => true);
    const ctl = new ClipboardConsentController({ copyFn });

    await ctl.handleClipboardSet("clipboard", toB64("first-copy"));
    expect(await ctl.allowOnce()).toBe(true);
    expect(copyFn).toHaveBeenCalledTimes(1);
    expect(copyFn).toHaveBeenCalledWith("first-copy");
    expect(ctl.currentPolicy).toBe("ask");

    await ctl.handleClipboardSet("clipboard", toB64("second-copy"));
    expect(await ctl.alwaysAllow()).toBe(true);
    expect(ctl.currentPolicy).toBe("allow");
    expect(copyFn).toHaveBeenLastCalledWith("second-copy");

    // Subsequent events copy directly while policy is allow
    expect(await ctl.handleClipboardSet("clipboard", toB64("third-copy"))).toBe("copied");
    expect(copyFn).toHaveBeenCalledWith("third-copy");
  });

  it("ignores unsupported clipboard targets and invalid/oversized base64", async () => {
    const copyFn = vi.fn(async () => true);
    const ctl = new ClipboardConsentController({ copyFn, initialPolicy: "allow" });
    expect(await ctl.handleClipboardSet("primary", toB64("abc"))).toBe("ignored");
    expect(await ctl.handleClipboardSet("clipboard", "not-valid-base64!!!")).toBe("ignored");
    expect(copyFn).not.toHaveBeenCalled();
  });
});
