import type { KeyEventKind } from "@/lib/hexomux/types";

export interface ActiveGridTerminalEntry {
  surfaceId: string;
  muxId: string;
  terminalId: number;
  title: string;
  canWrite: () => boolean;
  sendText: (text: string) => boolean;
  sendKey: (key: string, modifiers?: number, kind?: KeyEventKind) => boolean;
  sendPaste: (data: string, encoding?: "utf8" | "base64") => boolean;
  sendRaw: (dataBase64: string) => boolean;
  focusTerminal: () => void;
}

let activeEntry: ActiveGridTerminalEntry | null = null;
const listeners = new Set<() => void>();

function notify(): void {
  for (const listener of listeners) {
    listener();
  }
}

export function registerActiveGridTerminal(entry: ActiveGridTerminalEntry): () => void {
  activeEntry = entry;
  notify();
  return () => {
    if (activeEntry === entry || activeEntry?.surfaceId === entry.surfaceId) {
      activeEntry = null;
      notify();
    }
  };
}

export function getActiveGridTerminal(): ActiveGridTerminalEntry | null {
  return activeEntry;
}

export function subscribeActiveGridTerminal(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
