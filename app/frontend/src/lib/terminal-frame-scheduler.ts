export const DEFAULT_FRAME_WRITE_BUDGET_MS = 2.0;
export const SINGLE_STREAM_SLICE_BYTES = 65536;
export const MULTI_STREAM_SLICE_BYTES = 8192;
const DEFAULT_FALLBACK_FRAME_MS = 16;

export type FrameSliceOutcome = "flushed" | "yielded" | "drained" | "backpressured";

export interface ScheduledStreamCallbacks {
  /** Flush up to `maxBytes` into xterm. Returns whether bytes were written and
   *  whether more buffered work remains ready for subsequent frames. */
  flushSlice: (maxBytes: number) => {
    outcome: FrameSliceOutcome;
    hasMore: boolean;
  };
  /** Higher values service earlier in the frame (e.g. active input > focused > neighbor). */
  getPriority?: () => number;
}

export interface TerminalFrameSchedulerOptions {
  frameBudgetMs?: number;
  singleStreamSliceBytes?: number;
  multiStreamSliceBytes?: number;
  now?: () => number;
  requestFrame?: (cb: () => void) => number;
  cancelFrame?: (id: number) => void;
}

interface RegisteredStream {
  id: number;
  callbacks: ScheduledStreamCallbacks;
}

function defaultRequestFrame(cb: () => void): number {
  if (typeof requestAnimationFrame === "function") {
    return requestAnimationFrame(() => cb());
  }
  return Number(globalThis.setTimeout(cb, DEFAULT_FALLBACK_FRAME_MS));
}

function defaultCancelFrame(id: number): void {
  if (typeof cancelAnimationFrame === "function") {
    cancelAnimationFrame(id);
    return;
  }
  globalThis.clearTimeout(id);
}

/**
 * Coordinates coalesced xterm.write flushes across all mounted terminals in a
 * single animation frame, enforcing a per-frame time budget while prioritizing
 * focused/active input and advancing a rotating round-robin cursor across all
 * remaining dirty streams so no visible neighbor starves.
 */
export class TerminalFrameScheduler {
  private readonly frameBudgetMs: number;
  private readonly singleStreamSliceBytes: number;
  private readonly multiStreamSliceBytes: number;
  private readonly now: () => number;
  private readonly requestFrame: (cb: () => void) => number;
  private readonly cancelFrame: (id: number) => void;

  private nextStreamId = 1;
  private readonly streams = new Map<number, RegisteredStream>();
  private readonly order: number[] = [];
  private readonly dirtyIds = new Set<number>();
  private rrCursor = 0;
  private rafId: number | null = null;

  constructor(options: TerminalFrameSchedulerOptions = {}) {
    this.frameBudgetMs = options.frameBudgetMs ?? DEFAULT_FRAME_WRITE_BUDGET_MS;
    this.singleStreamSliceBytes = options.singleStreamSliceBytes ?? SINGLE_STREAM_SLICE_BYTES;
    this.multiStreamSliceBytes = options.multiStreamSliceBytes ?? MULTI_STREAM_SLICE_BYTES;
    this.now = options.now ?? (() => (typeof performance !== "undefined" ? performance.now() : Date.now()));
    this.requestFrame = options.requestFrame ?? defaultRequestFrame;
    this.cancelFrame = options.cancelFrame ?? defaultCancelFrame;
  }

  register(callbacks: ScheduledStreamCallbacks): number {
    const id = this.nextStreamId++;
    this.streams.set(id, { id, callbacks });
    this.order.push(id);
    return id;
  }

  unregister(id: number): void {
    this.streams.delete(id);
    this.dirtyIds.delete(id);
    const idx = this.order.indexOf(id);
    if (idx !== -1) {
      this.order.splice(idx, 1);
      if (this.order.length === 0) {
        this.rrCursor = 0;
      } else if (idx < this.rrCursor) {
        this.rrCursor -= 1;
      } else if (this.rrCursor >= this.order.length) {
        this.rrCursor = 0;
      }
    }
    if (this.dirtyIds.size === 0 && this.rafId !== null) {
      this.cancelFrame(this.rafId);
      this.rafId = null;
    }
  }

  markDirty(id: number): void {
    if (!this.streams.has(id)) return;
    this.dirtyIds.add(id);
    this.scheduleIfNeeded();
  }

  clearDirty(id: number): void {
    this.dirtyIds.delete(id);
    if (this.dirtyIds.size === 0 && this.rafId !== null) {
      this.cancelFrame(this.rafId);
      this.rafId = null;
    }
  }

  isScheduled(): boolean {
    return this.rafId !== null;
  }

  dirtyCount(): number {
    return this.dirtyIds.size;
  }

  private scheduleIfNeeded(): void {
    if (this.rafId !== null || this.dirtyIds.size === 0) return;
    this.rafId = this.requestFrame(() => this.flushFrame());
  }

  /** Execute one frame pass (exposed for deterministic testing when needed). */
  flushFrame(): void {
    this.rafId = null;
    if (this.dirtyIds.size === 0 || this.order.length === 0) return;

    const frameStart = this.now();
    const initialDirtyCount = this.dirtyIds.size;
    const sliceMaxBytes =
      initialDirtyCount <= 1 ? this.singleStreamSliceBytes : this.multiStreamSliceBytes;

    // Partition prioritized streams (e.g. focused / active input) ahead of
    // background neighbors, preserving strict FIFO within each stream.
    const prioritized: Array<{ id: number; priority: number }> = [];
    for (const id of this.dirtyIds) {
      const entry = this.streams.get(id);
      if (!entry) continue;
      const priority = entry.callbacks.getPriority?.() ?? 0;
      if (priority > 0) {
        prioritized.push({ id, priority });
      }
    }
    prioritized.sort((a, b) => b.priority - a.priority);

    const visited = new Set<number>();
    let slicesExecuted = 0;

    const runStream = (id: number): boolean => {
      if (slicesExecuted > 0 && this.now() - frameStart >= this.frameBudgetMs) {
        return false;
      }
      const entry = this.streams.get(id);
      if (!entry) {
        this.dirtyIds.delete(id);
        return true;
      }
      visited.add(id);
      const result = entry.callbacks.flushSlice(sliceMaxBytes);
      if (result.outcome === "flushed") {
        slicesExecuted += 1;
      }
      if (!result.hasMore || result.outcome === "drained" || result.outcome === "backpressured") {
        this.dirtyIds.delete(id);
      }
      return true;
    };

    for (const item of prioritized) {
      if (!this.dirtyIds.has(item.id)) continue;
      if (!runStream(item.id)) break;
    }

    const totalRegistered = this.order.length;
    if (totalRegistered > 0 && this.dirtyIds.size > 0) {
      const startCursor = this.rrCursor % totalRegistered;
      for (let offset = 0; offset < totalRegistered; offset++) {
        const idx = (startCursor + offset) % totalRegistered;
        const id = this.order[idx];
        if (visited.has(id) || !this.dirtyIds.has(id)) continue;
        if (slicesExecuted > 0 && this.now() - frameStart >= this.frameBudgetMs) {
          break;
        }
        this.rrCursor = (idx + 1) % totalRegistered;
        runStream(id);
      }
    }

    this.scheduleIfNeeded();
  }
}

export const terminalFrameScheduler = new TerminalFrameScheduler();
