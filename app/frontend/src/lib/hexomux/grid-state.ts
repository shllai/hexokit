import {
  TerminalMode,
  type CursorState,
  type GridRow,
  type GridSnapshotMsg,
  type GridUpdateMsg,
  type MouseTrackingMode,
  type ScreenBuffer,
  type TerminalEventBody,
} from "./types";

export const SYNC_OUTPUT_SAFETY_TIMEOUT_MS = 150;
export const MAX_HYPERLINK_ENTRIES = 4096;

export interface HyperlinkEntry {
  uri: string;
  idParam?: string;
}

export interface PresentedGridFrame {
  terminalId: bigint;
  incarnation: bigint;
  frameSeq: bigint;
  cols: number;
  rows: number;
  screen: ScreenBuffer;
  cursor: CursorState;
  modes: number;
  title: string;
  scrollbackLines: number;
  rowsData: readonly GridRow[];
  /** Monotonic presentation generation incremented on every committed frame. */
  generation: number;
}

export interface GridStateCallbacks {
  onPresent?: (frame: PresentedGridFrame, dirtyRows: ReadonlySet<number> | "all") => void;
  onNeedResync?: (lastSeenSeq: bigint) => void;
}

interface WorkingState {
  terminalId: bigint;
  incarnation: bigint;
  frameSeq: bigint;
  cols: number;
  rows: number;
  screen: ScreenBuffer;
  cursor: CursorState;
  modes: number;
  title: string;
  scrollbackLines: number;
  rowsData: GridRow[];
}

/**
 * Authoritative per-terminal grid buffer, ?2026 synchronized-output stager,
 * baseSeq gap resync detector, ordered terminalEvent deduplicator, and bounded
 * LRU hyperlink table.
 */
export class GridTerminalState {
  private callbacks: GridStateCallbacks;
  private working: WorkingState | null = null;
  private presented: PresentedGridFrame | null = null;
  private pendingDirtyRows: Set<number> | "all" = new Set();
  private generation = 0;

  private outOfSync = false;
  private resyncRequestedForSeq: bigint | null = null;
  private syncTimer: ReturnType<typeof setTimeout> | null = null;

  private eventIncarnation: bigint | null = null;
  private lastEventSeq = 0n;
  private readonly hyperlinks = new Map<number, HyperlinkEntry>();

  constructor(callbacks: GridStateCallbacks = {}) {
    this.callbacks = callbacks;
  }

  setCallbacks(callbacks: GridStateCallbacks): void {
    this.callbacks = callbacks;
  }

  get isOutOfSync(): boolean {
    return this.outOfSync;
  }

  get currentFrameSeq(): bigint {
    return this.working?.frameSeq ?? 0n;
  }

  get currentIncarnation(): bigint | null {
    return this.working?.incarnation ?? this.eventIncarnation;
  }

  get isSynchronizedPending(): boolean {
    return this.syncTimer !== null;
  }

  getPresentedFrame(): PresentedGridFrame | null {
    return this.presented;
  }

  getHyperlink(id: number): HyperlinkEntry | undefined {
    const entry = this.hyperlinks.get(id);
    if (!entry) return undefined;
    // Refresh LRU recency
    this.hyperlinks.delete(id);
    this.hyperlinks.set(id, entry);
    return entry;
  }

  get hyperlinkCount(): number {
    return this.hyperlinks.size;
  }

  /** Reset frame and event state (e.g., when switching target terminal). */
  reset(): void {
    this.clearSyncTimer();
    this.working = null;
    this.presented = null;
    this.pendingDirtyRows = new Set();
    this.outOfSync = false;
    this.resyncRequestedForSeq = null;
    this.eventIncarnation = null;
    this.lastEventSeq = 0n;
    this.hyperlinks.clear();
  }

  dispose(): void {
    this.clearSyncTimer();
  }

  applySnapshot(msg: GridSnapshotMsg): boolean {
    if (this.working && msg.ref.incarnation < this.working.incarnation) {
      return false;
    }
    if (this.working && msg.ref.terminalId === this.working.terminalId && msg.ref.incarnation > this.working.incarnation) {
      this.resetEventsForIncarnation(msg.ref.incarnation);
    } else if (this.eventIncarnation === null) {
      this.eventIncarnation = msg.ref.incarnation;
    }

    this.working = {
      terminalId: msg.ref.terminalId,
      incarnation: msg.ref.incarnation,
      frameSeq: msg.frameSeq,
      cols: msg.cols,
      rows: msg.rows,
      screen: msg.screen,
      cursor: msg.cursor,
      modes: msg.modes,
      title: msg.title,
      scrollbackLines: msg.scrollbackLines,
      rowsData: msg.rowsData.slice(),
    };
    this.outOfSync = false;
    this.resyncRequestedForSeq = null;
    this.pendingDirtyRows = "all";

    this.handleSynchronizedStaging(msg.modes);
    return true;
  }

  applyUpdate(msg: GridUpdateMsg): boolean {
    if (!this.working) {
      this.markOutOfSync(0n);
      return false;
    }
    if (msg.ref.terminalId !== this.working.terminalId) {
      return false;
    }
    if (msg.ref.incarnation < this.working.incarnation) {
      return false;
    }
    if (msg.ref.incarnation > this.working.incarnation) {
      this.markOutOfSync(0n);
      return false;
    }
    if (this.outOfSync) {
      // Ignore deltas until an atomic GRID_SNAPSHOT arrives.
      return false;
    }
    if (
      msg.baseSeq !== this.working.frameSeq ||
      msg.frameSeq <= msg.baseSeq ||
      msg.cols !== this.working.cols ||
      msg.rows !== this.working.rows
    ) {
      this.markOutOfSync(this.working.frameSeq);
      return false;
    }

    // Copy-on-write if presented still aliases working.rowsData so a staged
    // ?2026 frame never tears the currently presented buffer.
    if (this.presented && this.presented.rowsData === this.working.rowsData) {
      this.working.rowsData = this.working.rowsData.slice();
    }

    for (const dr of msg.dirtyRows) {
      if (dr.rowIndex < this.working.rowsData.length) {
        this.working.rowsData[dr.rowIndex] = dr.row;
        if (this.pendingDirtyRows !== "all") {
          this.pendingDirtyRows.add(dr.rowIndex);
        }
      }
    }

    this.working.frameSeq = msg.frameSeq;
    this.working.screen = msg.screen;
    this.working.cursor = msg.cursor;
    this.working.modes = msg.modes;
    if (msg.title !== null) {
      this.working.title = msg.title;
    }
    this.working.scrollbackLines = msg.scrollbackLines;

    this.handleSynchronizedStaging(msg.modes);
    return true;
  }

  /**
   * Deduplicate an ordered one-shot terminalEvent by (terminalId, incarnation, eventSeq).
   * Returns true if the event is new and applied, false if stale or duplicate.
   */
  applyTerminalEvent(
    terminalId: bigint,
    incarnation: bigint,
    eventSeq: bigint,
    event: TerminalEventBody,
  ): boolean {
    if (this.working && terminalId !== this.working.terminalId) {
      return false;
    }
    if (this.eventIncarnation !== null && incarnation < this.eventIncarnation) {
      return false;
    }
    if (this.eventIncarnation === null || incarnation > this.eventIncarnation) {
      this.resetEventsForIncarnation(incarnation);
    }
    if (eventSeq <= this.lastEventSeq) {
      return false;
    }
    this.lastEventSeq = eventSeq;

    if (event.type === "hyperlinkDefine") {
      this.setHyperlink(event.hyperlinkId, {
        uri: event.uri,
        idParam: event.idParam,
      });
    }
    return true;
  }

  /** Force-flush any staged ?2026 frame immediately (e.g., on safety timeout). */
  flushPendingSync(): void {
    this.clearSyncTimer();
    this.commitWorking();
  }

  private resetEventsForIncarnation(incarnation: bigint): void {
    this.eventIncarnation = incarnation;
    this.lastEventSeq = 0n;
    this.hyperlinks.clear();
  }

  private setHyperlink(id: number, entry: HyperlinkEntry): void {
    if (this.hyperlinks.has(id)) {
      this.hyperlinks.delete(id);
    } else if (this.hyperlinks.size >= MAX_HYPERLINK_ENTRIES) {
      const oldestKey = this.hyperlinks.keys().next().value;
      if (oldestKey !== undefined) {
        this.hyperlinks.delete(oldestKey);
      }
    }
    this.hyperlinks.set(id, entry);
  }

  private markOutOfSync(lastSeenSeq: bigint): void {
    this.outOfSync = true;
    if (this.resyncRequestedForSeq !== lastSeenSeq) {
      this.resyncRequestedForSeq = lastSeenSeq;
      this.callbacks.onNeedResync?.(lastSeenSeq);
    }
  }

  private handleSynchronizedStaging(modes: number): void {
    const syncActive = (modes & TerminalMode.SynchronizedOutput) !== 0;
    if (syncActive) {
      if (this.syncTimer === null) {
        this.syncTimer = setTimeout(() => {
          this.syncTimer = null;
          this.commitWorking();
        }, SYNC_OUTPUT_SAFETY_TIMEOUT_MS);
      }
      return;
    }
    this.clearSyncTimer();
    this.commitWorking();
  }

  private clearSyncTimer(): void {
    if (this.syncTimer !== null) {
      clearTimeout(this.syncTimer);
      this.syncTimer = null;
    }
  }

  private commitWorking(): void {
    if (!this.working) return;
    this.generation++;
    const dirty = this.pendingDirtyRows;
    this.pendingDirtyRows = new Set();

    const frame: PresentedGridFrame = {
      terminalId: this.working.terminalId,
      incarnation: this.working.incarnation,
      frameSeq: this.working.frameSeq,
      cols: this.working.cols,
      rows: this.working.rows,
      screen: this.working.screen,
      cursor: this.working.cursor,
      modes: this.working.modes,
      title: this.working.title,
      scrollbackLines: this.working.scrollbackLines,
      rowsData: this.working.rowsData,
      generation: this.generation,
    };
    this.presented = frame;
    this.callbacks.onPresent?.(frame, dirty);
  }
}

/** Derive active mouse tracking mode from TerminalModes bitmask. */
export function mouseTrackingFromModes(modes: number): MouseTrackingMode {
  if ((modes & TerminalMode.MouseAnyEvent) !== 0) return "anyEvent";
  if ((modes & TerminalMode.MouseButtonEvent) !== 0) return "buttonEvent";
  if ((modes & TerminalMode.MouseX10) !== 0) return "x10";
  return "off";
}
