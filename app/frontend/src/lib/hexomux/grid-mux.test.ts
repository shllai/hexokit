import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { GridTerminalMux } from "./grid-mux";
import {
  GRID_BIN_KIND_SCROLLBACK,
  GRID_BIN_KIND_SNAPSHOT,
  Opcode,
} from "./types";

const TESTDATA_DIR = resolve(
  __dirname,
  "../../../../backend/internal/hexomux/testdata",
);

class MockWebSocket {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSING = 2;
  static readonly CLOSED = 3;
  static instances: MockWebSocket[] = [];

  readonly CONNECTING = 0;
  readonly OPEN = 1;
  readonly CLOSING = 2;
  readonly CLOSED = 3;

  readonly url: string;
  binaryType = "blob";
  readyState = MockWebSocket.CONNECTING;
  sent: Array<Record<string, unknown>> = [];
  onopen: ((ev: Event) => void) | null = null;
  onmessage: ((ev: MessageEvent) => void) | null = null;
  onclose: ((ev: CloseEvent) => void) | null = null;
  onerror: ((ev: Event) => void) | null = null;

  constructor(url: string) {
    this.url = url;
    MockWebSocket.instances.push(this);
  }

  send(data: string): void {
    this.sent.push(JSON.parse(data) as Record<string, unknown>);
  }

  close(): void {
    this.readyState = MockWebSocket.CLOSED;
    this.onclose?.(new CloseEvent("close"));
  }

  simulateOpen(): void {
    this.readyState = MockWebSocket.OPEN;
    this.onopen?.(new Event("open"));
  }

  simulateJson(obj: unknown): void {
    this.onmessage?.({ data: JSON.stringify(obj) } as MessageEvent);
  }

  simulateBinary(buf: ArrayBuffer): void {
    this.onmessage?.({ data: buf } as MessageEvent);
  }
}

function loadRawSnapshotPayload(): Uint8Array {
  const bytes = new Uint8Array(
    readFileSync(resolve(TESTDATA_DIR, "normal_screen_basic.hmx")),
  );
  let off = 0;
  while (off < bytes.length) {
    const view = new DataView(bytes.buffer, bytes.byteOffset + off);
    const opcode = view.getUint16(6, true);
    const len = view.getUint32(16, true);
    if (opcode === Opcode.GridSnapshot) {
      return bytes.subarray(off + 20, off + 20 + len);
    }
    off += 20 + len;
  }
  throw new Error("snapshot not found");
}

function wrapWsSnapshot(streamId: number, payload: Uint8Array): ArrayBuffer {
  const buf = new Uint8Array(5 + payload.length);
  new DataView(buf.buffer).setUint32(0, streamId, false);
  buf[4] = GRID_BIN_KIND_SNAPSHOT;
  buf.set(payload, 5);
  return buf.buffer;
}

describe("GridTerminalMux", () => {
  const origWs = globalThis.WebSocket;

  beforeEach(() => {
    MockWebSocket.instances = [];
    globalThis.WebSocket = MockWebSocket as unknown as typeof WebSocket;
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
    globalThis.WebSocket = origWs;
  });

  it("multiplexes independent streams and switches one pane without disturbing another", () => {
    const mux = new GridTerminalMux();
    const onSubA = vi.fn();
    const onSnapA = vi.fn();
    const onSubB = vi.fn();
    const onSnapB = vi.fn();

    const handleA = mux.subscribe(
      { muxId: "default", terminalId: 1 },
      { onSubscribed: onSubA, onSnapshot: onSnapA },
    );
    const handleB = mux.subscribe(
      { muxId: "default", terminalId: 2 },
      { onSubscribed: onSubB, onSnapshot: onSnapB },
    );

    expect(MockWebSocket.instances).toHaveLength(1);
    const ws = MockWebSocket.instances[0];
    expect(ws.url).toContain("/ws/grid/terminals");
    ws.simulateOpen();

    expect(ws.sent.filter((m) => m.op === "subscribe")).toHaveLength(2);

    ws.simulateJson({
      op: "subscribed",
      id: handleA.id,
      muxId: "default",
      terminalId: 1,
      incarnation: 10,
      priority: "high",
      effectiveMaxFps: 60,
      isOwner: true,
    });
    ws.simulateJson({
      op: "subscribed",
      id: handleB.id,
      muxId: "default",
      terminalId: 2,
      incarnation: 20,
      priority: "high",
      effectiveMaxFps: 60,
      isOwner: true,
    });

    // Switch Pane A to terminal 3 while Pane B keeps streaming terminal 2
    handleA.unsubscribe();
    const handleA2 = mux.subscribe(
      { muxId: "default", terminalId: 3 },
      { onSubscribed: onSubA, onSnapshot: onSnapA },
    );
    expect(handleA2.id).not.toBe(handleA.id);

    const snap = loadRawSnapshotPayload();
    ws.simulateBinary(wrapWsSnapshot(handleB.id, snap));
    expect(onSnapB).toHaveBeenCalledTimes(1);
    expect(onSnapA).not.toHaveBeenCalled();

    ws.simulateBinary(wrapWsSnapshot(handleA2.id, snap));
    expect(onSnapA).toHaveBeenCalledTimes(1);

    // Focus routing
    handleB.focus();
    expect(ws.sent.at(-1)).toEqual({ op: "focus", id: handleB.id });

    mux.close();
  });

  it("reconnects with backoff and never auto-escalates takeOwnership on reconnect", () => {
    const mux = new GridTerminalMux();
    const handle = mux.subscribe({
      muxId: "default",
      terminalId: 1,
      takeOwnership: true,
    });

    const ws1 = MockWebSocket.instances[0];
    ws1.simulateOpen();
    expect(ws1.sent[0]).toMatchObject({
      op: "subscribe",
      takeOwnership: true,
    });

    ws1.simulateJson({
      op: "subscribed",
      id: handle.id,
      muxId: "default",
      terminalId: 1,
      incarnation: 4,
      priority: "high",
      effectiveMaxFps: 60,
      isOwner: true,
    });

    // Simulate drop -> reconnect
    ws1.close();
    vi.advanceTimersByTime(1000);
    expect(MockWebSocket.instances).toHaveLength(2);
    const ws2 = MockWebSocket.instances[1];
    ws2.simulateOpen();

    expect(ws2.sent[0].op).toBe("subscribe");
    expect(ws2.sent[0].takeOwnership).toBeUndefined();
    expect(ws2.sent[0].incarnation).toBe(4);

    mux.close();
  });

  it("enforces readOnly guard client-side and resolves scrollbackGet by reqId", async () => {
    const mux = new GridTerminalMux();
    const ro = mux.subscribe({
      muxId: "default",
      terminalId: 1,
      readOnly: true,
    });
    const ws = MockWebSocket.instances[0];
    ws.simulateOpen();
    ws.simulateJson({
      op: "subscribed",
      id: ro.id,
      muxId: "default",
      terminalId: 1,
      incarnation: 2,
      priority: "normal",
      effectiveMaxFps: 30,
      isOwner: false,
    });

    expect(ro.inputText("hello")).toBe(false);
    expect(ro.resize(80, 24)).toBe(false);
    expect(ws.sent.some((m) => m.op === "inputText" || m.op === "resize")).toBe(false);

    // ScrollbackGet still works for readOnly observers
    const sbPromise = ro.scrollbackGet({ kind: "offsetFromBottom", offset: 0 }, 50);
    const reqMsg = ws.sent.find((m) => m.op === "scrollbackGet")!;
    expect(reqMsg).toBeTruthy();

    const sbBuf = new ArrayBuffer(9 + 16 + 4 + 4 + 8 + 8 + 8 + 8 + 2 + 2 + 2);
    const view = new DataView(sbBuf);
    view.setUint32(0, ro.id, false);
    new Uint8Array(sbBuf)[4] = GRID_BIN_KIND_SCROLLBACK;
    view.setUint32(5, reqMsg.reqId as number, false);
    let p = 9;
    view.setBigUint64(p, 1n, true); p += 8;
    view.setBigUint64(p, 2n, true); p += 8;
    view.setUint32(p, 0, true); p += 4;
    view.setUint32(p, 0, true); p += 4;
    view.setBigUint64(p, 1n, true); p += 8;
    view.setBigUint64(p, 1n, true); p += 8;
    view.setBigUint64(p, 0n, true); p += 8;
    view.setBigUint64(p, 0n, true); p += 8;
    view.setUint16(p, 0, true); p += 2;
    view.setUint16(p, 80, true); p += 2;
    view.setUint16(p, 0, true); p += 2;
    ws.simulateBinary(sbBuf);

    const page = await sbPromise;
    expect(page.cols).toBe(80);

    mux.close();
  });

  it("pauses streams on page hidden and restores requested priority on visible", () => {
    const mux = new GridTerminalMux();
    mux.subscribe({ muxId: "default", terminalId: 1, priority: "high" });
    const ws = MockWebSocket.instances[0];
    ws.simulateOpen();

    Object.defineProperty(document, "visibilityState", {
      value: "hidden",
      configurable: true,
    });
    document.dispatchEvent(new Event("visibilitychange"));
    expect(ws.sent.at(-1)).toMatchObject({ op: "setPriority", priority: "paused" });

    Object.defineProperty(document, "visibilityState", {
      value: "visible",
      configurable: true,
    });
    document.dispatchEvent(new Event("visibilitychange"));
    expect(ws.sent.some((m) => m.op === "setPriority" && m.priority === "high")).toBe(true);

    mux.close();
  });

  it("blocks resize and input frames after ownershipChanged demotes owner until regained", () => {
    const mux = new GridTerminalMux();
    const handle = mux.subscribe({ muxId: "default", terminalId: 1 });
    const ws = MockWebSocket.instances[0];
    ws.simulateOpen();
    ws.simulateJson({
      op: "subscribed",
      id: handle.id,
      muxId: "default",
      terminalId: 1,
      incarnation: 3,
      priority: "high",
      effectiveMaxFps: 60,
      isOwner: true,
    });

    expect(handle.inputText("ok")).toBe(true);
    expect(handle.resize(80, 24)).toBe(true);

    // Demoted via ownershipChanged
    ws.simulateJson({
      op: "terminalEvent",
      id: handle.id,
      terminalId: 1,
      incarnation: 3,
      eventSeq: 1,
      event: { type: "ownershipChanged", ownerConnected: true, isOwner: false },
    });
    expect(handle.isOwner).toBe(false);
    expect(handle.inputText("blocked")).toBe(false);
    expect(handle.inputKey("Enter")).toBe(false);
    expect(handle.resize(90, 30)).toBe(false);

    // Regained via ownershipChanged
    ws.simulateJson({
      op: "terminalEvent",
      id: handle.id,
      terminalId: 1,
      incarnation: 3,
      eventSeq: 2,
      event: { type: "ownershipChanged", ownerConnected: true, isOwner: true },
    });
    expect(handle.isOwner).toBe(true);
    expect(handle.inputText("restored")).toBe(true);
    expect(handle.resize(90, 30)).toBe(true);

    mux.close();
  });
});
