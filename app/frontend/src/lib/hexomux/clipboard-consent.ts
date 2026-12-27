import { copyToClipboard } from "@/lib/clipboard";
import { MAX_PASTE_LEN, type ClipboardTarget } from "./types";

export type ClipboardConsentPolicy = "ask" | "allow" | "deny";

export interface PendingClipboardRequest {
  id: number;
  target: ClipboardTarget;
  text: string;
  byteLength: number;
  preview: string;
}

const PREVIEW_MAX_CHARS = 80;
const utf8Decoder = new TextDecoder("utf-8", { fatal: false });

export function decodeClipboardBase64(dataBase64: string): { text: string; byteLength: number } | null {
  try {
    const bin = atob(dataBase64);
    if (bin.length > MAX_PASTE_LEN) return null;
    const bytes = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) {
      bytes[i] = bin.charCodeAt(i);
    }
    return {
      text: utf8Decoder.decode(bytes),
      byteLength: bytes.byteLength,
    };
  } catch {
    return null;
  }
}

function makePreview(text: string): string {
  const singleLine = text.replace(/[\r\n\t]+/g, " ").trim();
  if (singleLine.length <= PREVIEW_MAX_CHARS) return singleLine;
  return `${singleLine.slice(0, PREVIEW_MAX_CHARS - 1)}…`;
}

export class ClipboardConsentController {
  private policy: ClipboardConsentPolicy = "ask";
  private pending: PendingClipboardRequest | null = null;
  private nextId = 1;
  private readonly copyFn: (text: string) => Promise<boolean>;
  private readonly allowedTargets: ReadonlySet<ClipboardTarget>;
  private readonly listeners = new Set<() => void>();

  constructor(opts?: {
    initialPolicy?: ClipboardConsentPolicy;
    copyFn?: (text: string) => Promise<boolean>;
    allowedTargets?: ReadonlyArray<ClipboardTarget>;
  }) {
    this.policy = opts?.initialPolicy ?? "ask";
    this.copyFn = opts?.copyFn ?? copyToClipboard;
    this.allowedTargets = new Set(opts?.allowedTargets ?? ["clipboard"]);
  }

  get currentPolicy(): ClipboardConsentPolicy {
    return this.policy;
  }

  get pendingRequest(): PendingClipboardRequest | null {
    return this.pending;
  }

  subscribe(cb: () => void): () => void {
    this.listeners.add(cb);
    return () => {
      this.listeners.delete(cb);
    };
  }

  setPolicy(policy: ClipboardConsentPolicy): void {
    this.policy = policy;
    if (policy === "deny") {
      this.pending = null;
    }
    this.notify();
  }

  reset(): void {
    this.pending = null;
    this.notify();
  }

  async handleClipboardSet(
    target: ClipboardTarget,
    dataBase64: string,
  ): Promise<"ignored" | "pending" | "copied"> {
    if (!this.allowedTargets.has(target)) {
      return "ignored";
    }
    const decoded = decodeClipboardBase64(dataBase64);
    if (!decoded) {
      return "ignored";
    }

    if (this.policy === "deny") {
      return "ignored";
    }
    if (this.policy === "allow") {
      await this.copyFn(decoded.text);
      return "copied";
    }

    this.pending = {
      id: this.nextId++,
      target,
      text: decoded.text,
      byteLength: decoded.byteLength,
      preview: makePreview(decoded.text),
    };
    this.notify();
    return "pending";
  }

  async allowOnce(): Promise<boolean> {
    const req = this.pending;
    if (!req) return false;
    this.pending = null;
    this.notify();
    return this.copyFn(req.text);
  }

  async alwaysAllow(): Promise<boolean> {
    const req = this.pending;
    this.policy = "allow";
    this.pending = null;
    this.notify();
    if (!req) return false;
    return this.copyFn(req.text);
  }

  deny(): void {
    if (!this.pending) return;
    this.pending = null;
    this.notify();
  }

  private notify(): void {
    for (const cb of this.listeners) {
      cb();
    }
  }
}
