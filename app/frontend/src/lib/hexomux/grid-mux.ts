import { decodeWsBinaryFrame } from "./codec";
import {
  GRID_BIN_KIND_SCROLLBACK,
  GRID_BIN_KIND_SNAPSHOT,
  GRID_BIN_KIND_UPDATE,
  type GridSnapshotMsg,
  type GridUpdateMsg,
  type GridWsClientControl,
  type GridWsServerControl,
  type KeyEventKind,
  type MouseButton,
  type MouseEventKind,
  type ScrollbackPageMsg,
  type StreamPriority,
} from "./types";

export const GRID_MUX_RECONNECT_BASE_MS = 1000;
export const GRID_MUX_RECONNECT_CAP_MS = 30000;
export const GRID_MUX_HEARTBEAT_INTERVAL_MS = 30000;
export const GRID_MUX_LIVENESS_TIMEOUT_MS = 60000;
export const GRID_MUX_WAKE_PROBE_TIMEOUT_MS = 3000;
export const GRID_MUX_SCROLLBACK_TIMEOUT_MS = 10000;

export interface SubscribeStreamOpts {
  muxId: string;
  terminalId: number;
  incarnation?: number;
  priority?: StreamPriority;
  maxFps?: number;
  readOnly?: boolean;
  takeOwnership?: boolean;
  includeEvents?: boolean;
}

export type SubscribedEvent = Extract<GridWsServerControl, { op: "subscribed" }>;
export type UnsubscribedEvent = Extract<GridWsServerControl, { op: "unsubscribed" }>;
export type StreamErrorEvent = Extract<GridWsServerControl, { op: "error" }>;
export type StateChangedEvent = Extract<GridWsServerControl, { op: "stateChanged" }>;
export type TerminalEventOut = Extract<GridWsServerControl, { op: "terminalEvent" }>;

export interface GridStreamCallbacks {
  onSubscribed?: (msg: SubscribedEvent) => void;
  onUnsubscribed?: (msg: UnsubscribedEvent) => void;
  onError?: (msg: StreamErrorEvent) => void;
  onStateChanged?: (msg: StateChangedEvent) => void;
  onTerminalEvent?: (msg: TerminalEventOut) => void;
  onSnapshot?: (msg: GridSnapshotMsg) => void;
  onUpdate?: (msg: GridUpdateMsg) => void;
}

export type ScrollbackAnchorInput =
  | { kind: "offsetFromBottom"; offset: number }
  | { kind: "beforeLineId"; lineId: number }
  | { kind: "fromLineId"; lineId: number };

export interface GridStreamHandle {
  readonly id: number;
  readonly muxId: string;
  readonly terminalId: number;
  readonly incarnation: number;
  readonly readOnly: boolean;
  readonly isOwner: boolean;
  setCallbacks(callbacks: GridStreamCallbacks): void;
  focus(): void;
  resync(lastSeenSeq: number | bigint): void;
  setPriority(priority: StreamPriority, maxFps?: number): void;
  setOffscreenPaused(paused: boolean): void;
  inputText(text: string): boolean;
  inputKey(key: string, modifiers?: number, kind?: KeyEventKind): boolean;
  inputPaste(data: string, encoding?: "utf8" | "base64"): boolean;
  inputRaw(dataBase64: string): boolean;
  inputMouse(
    kind: MouseEventKind,
    button: MouseButton,
    col: number,
    row: number,
    modifiers?: number,
  ): boolean;
  inputFocus(focused: boolean): boolean;
  resize(cols: number, rows: number, cellWidthPx?: number, cellHeightPx?: number): boolean;
  scrollbackGet(anchor: ScrollbackAnchorInput, limit: number): Promise<ScrollbackPageMsg>;
  unsubscribe(): void;
}

interface PendingScrollbackReq {
  streamId: number;
  resolve: (page: ScrollbackPageMsg) => void;
  reject: (err: Error) => void;
  timer: ReturnType<typeof setTimeout>;
}

interface InternalStream {
  id: number;
  opts: SubscribeStreamOpts;
  requestedPriority: StreamPriority;
  offscreenPaused: boolean;
  incarnation: number;
  isOwner: boolean;
  hasSubscribedOnce: boolean;
  closed: boolean;
  callbacks: GridStreamCallbacks;
}

function gridTerminalsSocketURL(): string {
  const proto = window.location.protocol === "https:" ? "wss:" : "ws:";
  return `${proto}//${window.location.host}/ws/grid/terminals`;
}

export class GridTerminalMux {
  private ws: WebSocket | null = null;
  private nextStreamId = 1;
  private nextReqId = 1;
  private readonly streams = new Map<number, InternalStream>();
  private readonly pendingScrollback = new Map<number, PendingScrollbackReq>();
  private focusedStreamId = 0;

  private backoff = GRID_MUX_RECONNECT_BASE_MS;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private heartbeatTimer: ReturnType<typeof setInterval> | null = null;
  private wakeProbeTimer: ReturnType<typeof setTimeout> | null = null;
  private outstandingPingSince: number | null = null;
  private openedAt = 0;
  private pageHidden = false;
  private closed = false;
  private listenersRegistered = false;

  private readonly onWakeEvent = () => {
    this.probeLiveness();
  };

  private readonly onVisibilityEvent = () => {
    if (typeof document === "undefined") return;
    if (document.visibilityState === "hidden") {
      this.pageHidden = true;
      for (const st of this.streams.values()) {
        if (!st.closed && !st.offscreenPaused) {
          this.sendControl({ op: "setPriority", id: st.id, priority: "paused" });
        }
      }
    } else if (document.visibilityState === "visible") {
      this.pageHidden = false;
      for (const st of this.streams.values()) {
        if (!st.closed && !st.offscreenPaused) {
          this.sendControl({
            op: "setPriority",
            id: st.id,
            priority: st.requestedPriority,
            maxFps: st.opts.maxFps,
          });
        }
      }
      this.probeLiveness();
    }
  };

  get activeStreamCount(): number {
    return this.streams.size;
  }

  get currentFocusedStreamId(): number {
    return this.focusedStreamId;
  }

  get socketState(): number {
    return this.ws ? this.ws.readyState : WebSocket.CLOSED;
  }

  subscribe(opts: SubscribeStreamOpts, callbacks: GridStreamCallbacks = {}): GridStreamHandle {
    if (this.closed) {
      throw new Error("GridTerminalMux is closed");
    }
    const id = this.allocateStreamId();
    const defaultPriority: StreamPriority = opts.priority ?? (opts.readOnly ? "normal" : "high");
    const st: InternalStream = {
      id,
      opts: { ...opts, priority: defaultPriority },
      requestedPriority: defaultPriority,
      offscreenPaused: false,
      incarnation: opts.incarnation ?? 0,
      isOwner: false,
      hasSubscribedOnce: false,
      closed: false,
      callbacks,
    };
    this.streams.set(id, st);
    this.registerLifecycleListeners();
    this.ensureConnected();
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.sendSubscribe(st, false);
    }

    const mux = this;
    return {
      get id() {
        return st.id;
      },
      get muxId() {
        return st.opts.muxId;
      },
      get terminalId() {
        return st.opts.terminalId;
      },
      get incarnation() {
        return st.incarnation;
      },
      get readOnly() {
        return Boolean(st.opts.readOnly);
      },
      get isOwner() {
        return st.isOwner;
      },
      setCallbacks(nextCallbacks: GridStreamCallbacks) {
        st.callbacks = nextCallbacks;
      },
      focus() {
        if (st.closed) return;
        mux.setFocusedStream(st.id);
      },
      resync(lastSeenSeq: number | bigint) {
        if (st.closed) return;
        mux.sendControl({
          op: "resync",
          id: st.id,
          lastSeenSeq: Number(lastSeenSeq),
        });
      },
      setPriority(priority: StreamPriority, maxFps?: number) {
        if (st.closed) return;
        st.requestedPriority = priority;
        st.opts.priority = priority;
        if (maxFps !== undefined) st.opts.maxFps = maxFps;
        if (!mux.pageHidden && !st.offscreenPaused) {
          mux.sendControl({ op: "setPriority", id: st.id, priority, maxFps: st.opts.maxFps });
        }
      },
      setOffscreenPaused(paused: boolean) {
        if (st.closed || st.offscreenPaused === paused) return;
        st.offscreenPaused = paused;
        if (paused) {
          mux.sendControl({ op: "setPriority", id: st.id, priority: "paused" });
        } else if (!mux.pageHidden) {
          mux.sendControl({
            op: "setPriority",
            id: st.id,
            priority: st.requestedPriority,
            maxFps: st.opts.maxFps,
          });
        }
      },
      inputText(text: string) {
        if (!mux.canWriteStream(st)) return false;
        return mux.sendControl({
          op: "inputText",
          id: st.id,
          incarnation: st.incarnation,
          text,
        });
      },
      inputKey(key: string, modifiers = 0, kind: KeyEventKind = "press") {
        if (!mux.canWriteStream(st)) return false;
        return mux.sendControl({
          op: "inputKey",
          id: st.id,
          incarnation: st.incarnation,
          key,
          modifiers,
          kind,
        });
      },
      inputPaste(data: string, encoding: "utf8" | "base64" = "utf8") {
        if (!mux.canWriteStream(st)) return false;
        return mux.sendControl({
          op: "inputPaste",
          id: st.id,
          incarnation: st.incarnation,
          data,
          encoding,
        });
      },
      inputRaw(dataBase64: string) {
        if (!mux.canWriteStream(st)) return false;
        return mux.sendControl({
          op: "inputRaw",
          id: st.id,
          incarnation: st.incarnation,
          dataBase64,
        });
      },
      inputMouse(kind, button, col, row, modifiers = 0) {
        if (!mux.canWriteStream(st)) return false;
        return mux.sendControl({
          op: "inputMouse",
          id: st.id,
          incarnation: st.incarnation,
          kind,
          button,
          col,
          row,
          modifiers,
        });
      },
      inputFocus(focused: boolean) {
        if (!mux.canWriteStream(st)) return false;
        return mux.sendControl({
          op: "inputFocus",
          id: st.id,
          incarnation: st.incarnation,
          focused,
        });
      },
      resize(cols: number, rows: number, cellWidthPx?: number, cellHeightPx?: number) {
        if (!mux.canWriteStream(st)) return false;
        return mux.sendControl({
          op: "resize",
          id: st.id,
          incarnation: st.incarnation,
          cols,
          rows,
          cellWidthPx,
          cellHeightPx,
        });
      },
      scrollbackGet(anchor: ScrollbackAnchorInput, limit: number) {
        return mux.requestScrollback(st, anchor, limit);
      },
      unsubscribe() {
        mux.unsubscribeStream(st.id);
      },
    };
  }

  setFocusedStream(streamId: number): void {
    if (this.closed) return;
    if (streamId !== 0 && !this.streams.has(streamId)) return;
    this.focusedStreamId = streamId;
    this.sendControl({ op: "focus", id: streamId });
  }

  probeLiveness(minOpenMs = 0): void {
    if (this.closed || this.streams.size === 0) return;
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
      this.backoff = GRID_MUX_RECONNECT_BASE_MS;
      this.ensureConnected();
      return;
    }
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN) {
      if (!this.ws || this.ws.readyState === WebSocket.CLOSED) {
        this.ensureConnected();
      }
      return;
    }
    if (minOpenMs > 0 && Date.now() - this.openedAt < minOpenMs) return;
    if (this.wakeProbeTimer !== null) return;
    if (!this.sendControl({ op: "ping", ts: Date.now() })) return;
    this.wakeProbeTimer = setTimeout(() => {
      this.wakeProbeTimer = null;
      this.forceCloseForReconnect();
    }, GRID_MUX_WAKE_PROBE_TIMEOUT_MS);
  }

  close(): void {
    this.closed = true;
    this.unregisterLifecycleListeners();
    this.clearTimers();
    for (const req of this.pendingScrollback.values()) {
      clearTimeout(req.timer);
      req.reject(new Error("GridTerminalMux closed"));
    }
    this.pendingScrollback.clear();
    this.streams.clear();
    if (this.ws) {
      try {
        this.ws.close();
      } catch {
        // Ignore close errors
      }
      this.ws = null;
    }
  }

  private allocateStreamId(): number {
    for (let i = 0; i < 65536; i++) {
      const candidate = this.nextStreamId;
      this.nextStreamId = this.nextStreamId >= 0xfffffffe ? 1 : this.nextStreamId + 1;
      if (candidate !== 0 && !this.streams.has(candidate)) {
        return candidate;
      }
    }
    throw new Error("Exhausted stream IDs");
  }

  private allocateReqId(): number {
    const candidate = this.nextReqId;
    this.nextReqId = this.nextReqId >= 0xfffffffe ? 1 : this.nextReqId + 1;
    return candidate;
  }

  private canWriteStream(st: InternalStream): boolean {
    return !st.closed && !st.opts.readOnly && st.isOwner && st.incarnation > 0;
  }

  private unsubscribeStream(id: number): void {
    const st = this.streams.get(id);
    if (!st) return;
    st.closed = true;
    this.streams.delete(id);
    if (this.focusedStreamId === id) {
      this.focusedStreamId = 0;
    }
    for (const [reqId, req] of this.pendingScrollback.entries()) {
      if (req.streamId === id) {
        clearTimeout(req.timer);
        this.pendingScrollback.delete(reqId);
        req.reject(new Error("Stream unsubscribed"));
      }
    }
    this.sendControl({ op: "unsubscribe", id });
    if (this.streams.size === 0) {
      this.stopHeartbeat();
      if (this.reconnectTimer !== null) {
        clearTimeout(this.reconnectTimer);
        this.reconnectTimer = null;
      }
      if (this.ws && this.ws.readyState === WebSocket.OPEN) {
        try {
          this.ws.close();
        } catch {
          // Ignore close errors
        }
        this.ws = null;
      }
    }
  }

  private requestScrollback(
    st: InternalStream,
    anchor: ScrollbackAnchorInput,
    limit: number,
  ): Promise<ScrollbackPageMsg> {
    if (st.closed) {
      return Promise.reject(new Error("Stream is closed"));
    }
    if (st.incarnation <= 0) {
      return Promise.reject(new Error("Stream incarnation not yet established"));
    }
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN) {
      return Promise.reject(new Error("GridTerminalMux WebSocket is not open"));
    }
    const reqId = this.allocateReqId();
    return new Promise<ScrollbackPageMsg>((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pendingScrollback.delete(reqId);
        reject(new Error("Scrollback request timed out"));
      }, GRID_MUX_SCROLLBACK_TIMEOUT_MS);

      this.pendingScrollback.set(reqId, { streamId: st.id, resolve, reject, timer });
      const sent = this.sendControl({
        op: "scrollbackGet",
        id: st.id,
        reqId,
        incarnation: st.incarnation,
        anchor,
        limit,
      });
      if (!sent) {
        clearTimeout(timer);
        this.pendingScrollback.delete(reqId);
        reject(new Error("Failed to send scrollbackGet"));
      }
    });
  }

  private ensureConnected(): void {
    if (this.closed || this.streams.size === 0) return;
    if (
      this.ws &&
      (this.ws.readyState === WebSocket.OPEN || this.ws.readyState === WebSocket.CONNECTING)
    ) {
      return;
    }
    const ws = new WebSocket(gridTerminalsSocketURL());
    ws.binaryType = "arraybuffer";
    this.ws = ws;

    ws.onopen = () => {
      if (this.ws !== ws || this.closed) return;
      this.backoff = GRID_MUX_RECONNECT_BASE_MS;
      this.openedAt = Date.now();
      this.outstandingPingSince = null;
      this.syncHeartbeat();

      for (const st of this.streams.values()) {
        if (!st.closed) {
          this.sendSubscribe(st, st.hasSubscribedOnce);
        }
      }
      if (this.focusedStreamId !== 0 && this.streams.has(this.focusedStreamId)) {
        this.sendControl({ op: "focus", id: this.focusedStreamId });
      }
    };

    ws.onmessage = (event: MessageEvent) => {
      if (this.ws !== ws || this.closed) return;
      this.noteInboundTraffic();
      if (typeof event.data === "string") {
        this.handleTextFrame(event.data);
      } else if (event.data instanceof ArrayBuffer) {
        this.handleBinaryFrame(event.data);
      }
    };

    ws.onclose = () => {
      if (this.ws !== ws) return;
      this.ws = null;
      this.stopHeartbeat();
      this.cancelWakeProbe();
      for (const [reqId, req] of this.pendingScrollback.entries()) {
        clearTimeout(req.timer);
        this.pendingScrollback.delete(reqId);
        req.reject(new Error("WebSocket disconnected"));
      }
      if (!this.closed && this.streams.size > 0) {
        this.scheduleReconnect();
      }
    };

    ws.onerror = () => {
      // onclose handles reconnect
    };
  }

  private sendSubscribe(st: InternalStream, isReconnect: boolean): void {
    st.hasSubscribedOnce = true;
    const effectivePriority: StreamPriority =
      this.pageHidden || st.offscreenPaused ? "paused" : st.requestedPriority;

    this.sendControl({
      op: "subscribe",
      id: st.id,
      muxId: st.opts.muxId,
      terminalId: st.opts.terminalId,
      ...(st.incarnation > 0
        ? { incarnation: st.incarnation }
        : st.opts.incarnation !== undefined
          ? { incarnation: st.opts.incarnation }
          : {}),
      priority: effectivePriority,
      ...(st.opts.maxFps !== undefined ? { maxFps: st.opts.maxFps } : {}),
      ...(st.opts.readOnly ? { readOnly: true } : {}),
      // Never auto-escalate to takeOwnership on a reconnect.
      ...(!isReconnect && st.opts.takeOwnership ? { takeOwnership: true } : {}),
      ...(st.opts.includeEvents !== undefined ? { includeEvents: st.opts.includeEvents } : {}),
    });
  }

  private sendControl(msg: GridWsClientControl): boolean {
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN) return false;
    try {
      this.ws.send(JSON.stringify(msg));
      return true;
    } catch {
      return false;
    }
  }

  private handleTextFrame(raw: string): void {
    let parsed: GridWsServerControl;
    try {
      parsed = JSON.parse(raw) as GridWsServerControl;
    } catch {
      return;
    }

    switch (parsed.op) {
      case "pong":
        break;
      case "subscribed": {
        const st = this.streams.get(parsed.id);
        if (!st || st.closed) return;
        st.incarnation = parsed.incarnation;
        st.isOwner = parsed.isOwner;
        st.callbacks.onSubscribed?.(parsed);
        break;
      }
      case "unsubscribed": {
        const st = this.streams.get(parsed.id);
        if (!st) return;
        st.closed = true;
        this.streams.delete(parsed.id);
        if (this.focusedStreamId === parsed.id) {
          this.focusedStreamId = 0;
        }
        for (const [reqId, req] of this.pendingScrollback.entries()) {
          if (req.streamId === parsed.id) {
            clearTimeout(req.timer);
            this.pendingScrollback.delete(reqId);
            req.reject(new Error(`Stream unsubscribed: ${parsed.reason}`));
          }
        }
        st.callbacks.onUnsubscribed?.(parsed);
        break;
      }
      case "error": {
        if (parsed.reqId) {
          const pending = this.pendingScrollback.get(parsed.reqId);
          if (pending) {
            clearTimeout(pending.timer);
            this.pendingScrollback.delete(parsed.reqId);
            pending.reject(new Error(`${parsed.code}: ${parsed.message}`));
          }
        }
        const st = this.streams.get(parsed.id);
        st?.callbacks.onError?.(parsed);
        break;
      }
      case "stateChanged": {
        const st = this.streams.get(parsed.id);
        if (!st || st.closed) return;
        if (parsed.incarnation > st.incarnation) {
          st.incarnation = parsed.incarnation;
        }
        st.callbacks.onStateChanged?.(parsed);
        break;
      }
      case "terminalEvent": {
        const st = this.streams.get(parsed.id);
        if (!st || st.closed) return;
        if (parsed.event.type === "ownershipChanged") {
          st.isOwner = parsed.event.isOwner;
        }
        st.callbacks.onTerminalEvent?.(parsed);
        break;
      }
    }
  }

  private handleBinaryFrame(buf: ArrayBuffer): void {
    let decoded;
    try {
      decoded = decodeWsBinaryFrame(buf);
    } catch {
      return;
    }

    if (decoded.kind === GRID_BIN_KIND_SCROLLBACK) {
      const pending = this.pendingScrollback.get(decoded.reqId);
      if (pending) {
        clearTimeout(pending.timer);
        this.pendingScrollback.delete(decoded.reqId);
        pending.resolve(decoded.page);
      }
      return;
    }

    const st = this.streams.get(decoded.streamId);
    if (!st || st.closed) return;

    if (decoded.kind === GRID_BIN_KIND_SNAPSHOT) {
      const snapInc = Number(decoded.snapshot.ref.incarnation);
      if (snapInc > st.incarnation) {
        st.incarnation = snapInc;
      }
      st.callbacks.onSnapshot?.(decoded.snapshot);
    } else if (decoded.kind === GRID_BIN_KIND_UPDATE) {
      st.callbacks.onUpdate?.(decoded.update);
    }
  }

  private noteInboundTraffic(): void {
    this.outstandingPingSince = null;
    this.cancelWakeProbe();
  }

  private cancelWakeProbe(): void {
    if (this.wakeProbeTimer !== null) {
      clearTimeout(this.wakeProbeTimer);
      this.wakeProbeTimer = null;
    }
  }

  private syncHeartbeat(): void {
    if (this.ws && this.ws.readyState === WebSocket.OPEN && this.streams.size > 0) {
      if (this.heartbeatTimer === null) {
        this.heartbeatTimer = setInterval(() => this.heartbeatTick(), GRID_MUX_HEARTBEAT_INTERVAL_MS);
      }
    } else {
      this.stopHeartbeat();
    }
  }

  private stopHeartbeat(): void {
    if (this.heartbeatTimer !== null) {
      clearInterval(this.heartbeatTimer);
      this.heartbeatTimer = null;
    }
    this.outstandingPingSince = null;
  }

  private heartbeatTick(): void {
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN || this.streams.size === 0) {
      this.stopHeartbeat();
      return;
    }
    const now = Date.now();
    if (
      this.outstandingPingSince !== null &&
      now - this.outstandingPingSince >= GRID_MUX_LIVENESS_TIMEOUT_MS
    ) {
      this.forceCloseForReconnect();
      return;
    }
    if (this.outstandingPingSince === null) {
      this.outstandingPingSince = now;
    }
    this.sendControl({ op: "ping", ts: now });
  }

  private forceCloseForReconnect(): void {
    this.stopHeartbeat();
    this.cancelWakeProbe();
    const ws = this.ws;
    this.ws = null;
    if (ws) {
      try {
        ws.close();
      } catch {
        // Ignore close errors
      }
    }
    if (!this.closed && this.streams.size > 0) {
      this.scheduleReconnect();
    }
  }

  private scheduleReconnect(): void {
    if (this.reconnectTimer !== null || this.closed || this.streams.size === 0) return;
    const delay = this.backoff;
    this.backoff = Math.min(this.backoff * 2, GRID_MUX_RECONNECT_CAP_MS);
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      this.ensureConnected();
    }, delay);
  }

  private clearTimers(): void {
    this.stopHeartbeat();
    this.cancelWakeProbe();
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
  }

  private registerLifecycleListeners(): void {
    if (this.listenersRegistered || typeof window === "undefined") return;
    this.listenersRegistered = true;
    window.addEventListener("online", this.onWakeEvent);
    window.addEventListener("pageshow", this.onWakeEvent);
    if (typeof document !== "undefined") {
      document.addEventListener("visibilitychange", this.onVisibilityEvent);
    }
  }

  private unregisterLifecycleListeners(): void {
    if (!this.listenersRegistered || typeof window === "undefined") return;
    this.listenersRegistered = false;
    window.removeEventListener("online", this.onWakeEvent);
    window.removeEventListener("pageshow", this.onWakeEvent);
    if (typeof document !== "undefined") {
      document.removeEventListener("visibilitychange", this.onVisibilityEvent);
    }
  }
}

let singletonMux: GridTerminalMux | null = null;

export function getGridTerminalMux(): GridTerminalMux {
  if (!singletonMux) {
    singletonMux = new GridTerminalMux();
  }
  return singletonMux;
}
