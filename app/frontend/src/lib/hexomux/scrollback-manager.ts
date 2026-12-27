import {
  MAX_SCROLLBACK_PAGE_ROWS,
  ScrollbackPageFlag,
  type GridRow,
  type ScrollbackPageMsg,
} from "./types";
import type { ScrollbackAnchorInput } from "./grid-mux";

export const DEFAULT_SCROLLBACK_PAGE_SIZE = 128;
export const MAX_CACHED_SCROLLBACK_LINES = 8192;

export type ScrollbackFetcher = (
  anchor: ScrollbackAnchorInput,
  limit: number,
) => Promise<ScrollbackPageMsg>;

export class ScrollbackManager {
  private viewportOffset = 0;
  private totalLines = 0;
  private historyEpoch: bigint | null = null;
  private earliestLineId: bigint | null = null;
  private newestLineId: bigint | null = null;
  private hasMoreOlder = false;
  private historyTruncated = false;
  private altScreenActive = false;

  // Ordered oldest -> newest by insertion/trim, keyed by BigInt lineId
  private readonly lineCache = new Map<bigint, GridRow>();
  private inFlightFetch: Promise<void> | null = null;

  get offset(): number {
    return this.viewportOffset;
  }

  get totalScrollbackLines(): number {
    return this.totalLines;
  }

  get isScrolledUp(): boolean {
    return !this.altScreenActive && this.viewportOffset > 0;
  }

  get isAltScreenActive(): boolean {
    return this.altScreenActive;
  }

  get currentHistoryEpoch(): bigint | null {
    return this.historyEpoch;
  }

  get isHistoryTruncated(): boolean {
    return this.historyTruncated;
  }

  get canLoadMoreOlder(): boolean {
    return this.hasMoreOlder;
  }

  get cachedLineCount(): number {
    return this.lineCache.size;
  }

  reset(): void {
    this.viewportOffset = 0;
    this.totalLines = 0;
    this.historyEpoch = null;
    this.earliestLineId = null;
    this.newestLineId = null;
    this.hasMoreOlder = false;
    this.historyTruncated = false;
    this.altScreenActive = false;
    this.lineCache.clear();
    this.inFlightFetch = null;
  }

  /**
   * Update live frame metadata. Anchors viewportOffset if scrolled up when
   * new lines scroll off into scrollback; exits scrollback on alt-screen.
   */
  onGridState(scrollbackLines: number, altScreenActive: boolean): void {
    const prevTotal = this.totalLines;
    this.altScreenActive = altScreenActive;
    if (altScreenActive) {
      this.viewportOffset = 0;
    }

    const delta = scrollbackLines - prevTotal;
    if (delta > 0) {
      if (this.newestLineId !== null) {
        this.newestLineId += BigInt(delta);
      }
      if (!altScreenActive && this.viewportOffset > 0) {
        this.viewportOffset = Math.min(scrollbackLines, this.viewportOffset + delta);
      }
    } else if (scrollbackLines < prevTotal) {
      this.viewportOffset = Math.min(this.viewportOffset, scrollbackLines);
    }
    this.totalLines = scrollbackLines;
  }

  scrollBy(deltaLines: number): number {
    if (this.altScreenActive || this.totalLines === 0) {
      this.viewportOffset = 0;
      return 0;
    }
    const next = Math.max(0, Math.min(this.totalLines, this.viewportOffset + deltaLines));
    this.viewportOffset = next;
    return next;
  }

  scrollToOffset(offset: number): number {
    if (this.altScreenActive || this.totalLines === 0) {
      this.viewportOffset = 0;
      return 0;
    }
    const next = Math.max(0, Math.min(this.totalLines, Math.floor(offset)));
    this.viewportOffset = next;
    return next;
  }

  jumpToBottom(): void {
    this.viewportOffset = 0;
  }

  applyPage(page: ScrollbackPageMsg): void {
    if (this.historyEpoch !== null && page.historyEpoch !== this.historyEpoch) {
      this.lineCache.clear();
      this.newestLineId = null;
    }
    this.historyEpoch = page.historyEpoch;
    this.earliestLineId = page.earliestLineId;
    this.totalLines = page.totalLines;
    this.hasMoreOlder = (page.flags & ScrollbackPageFlag.HasMoreOlder) !== 0;
    this.historyTruncated = (page.flags & ScrollbackPageFlag.HistoryTruncated) !== 0;
    this.altScreenActive = (page.flags & ScrollbackPageFlag.AltScreenActive) !== 0;

    if (this.altScreenActive) {
      this.viewportOffset = 0;
    } else if ((page.flags & ScrollbackPageFlag.AnchorEvicted) !== 0) {
      this.viewportOffset = Math.min(this.viewportOffset, page.totalLines);
    } else {
      this.viewportOffset = Math.min(this.viewportOffset, page.totalLines);
    }

    if (page.rows.length > 0) {
      const lastInPageId = page.firstLineId + BigInt(page.rows.length - 1);
      const computedNewest = lastInPageId + BigInt(page.offsetFromBottom);
      if (this.newestLineId === null || computedNewest > this.newestLineId) {
        this.newestLineId = computedNewest;
      }
      for (let i = 0; i < page.rows.length; i++) {
        const lineId = page.firstLineId + BigInt(i);
        if (this.lineCache.has(lineId)) {
          this.lineCache.delete(lineId);
        }
        this.lineCache.set(lineId, page.rows[i]);
      }
      this.evictExcessCache();
    }
  }

  /**
   * Ensure cached scrollback rows cover the visible window [viewportOffset .. viewportOffset + visibleRows).
   */
  async ensureVisibleRange(
    visibleRows: number,
    fetcher: ScrollbackFetcher,
  ): Promise<void> {
    if (this.altScreenActive || this.viewportOffset === 0 || this.totalLines === 0) {
      return;
    }
    if (this.inFlightFetch) {
      return this.inFlightFetch;
    }

    const neededStartFromBottom = Math.max(0, this.viewportOffset - visibleRows);
    const neededEndFromBottom = Math.min(this.totalLines, this.viewportOffset + visibleRows);

    if (this.hasCachedRange(neededStartFromBottom, neededEndFromBottom)) {
      return;
    }

    const task = this.fetchRange(neededStartFromBottom, neededEndFromBottom, fetcher).finally(() => {
      if (this.inFlightFetch === task) {
        this.inFlightFetch = null;
      }
    });
    this.inFlightFetch = task;
    return task;
  }

  /**
   * Fetch all available scrollback (up to maxRows) in chronological order for Find/Export.
   */
  async loadAllForInspection(
    fetcher: ScrollbackFetcher,
    maxRows = MAX_CACHED_SCROLLBACK_LINES,
  ): Promise<GridRow[]> {
    if (this.altScreenActive || this.totalLines === 0) {
      return [];
    }
    const pageLimit = Math.min(DEFAULT_SCROLLBACK_PAGE_SIZE, MAX_SCROLLBACK_PAGE_ROWS);
    // Start from bottom if we don't yet know newestLineId
    if (this.newestLineId === null) {
      const firstPage = await fetcher({ kind: "offsetFromBottom", offset: 0 }, pageLimit);
      this.applyPage(firstPage);
    }

    let fetched = this.lineCache.size;
    let cursorLineId = this.oldestCachedLineId();
    while (
      cursorLineId !== null &&
      this.earliestLineId !== null &&
      cursorLineId > this.earliestLineId &&
      fetched < maxRows &&
      this.hasMoreOlder
    ) {
      const page = await fetcher({ kind: "beforeLineId", lineId: Number(cursorLineId) }, pageLimit);
      this.applyPage(page);
      if (page.rows.length === 0) break;
      const nextOldest = page.firstLineId;
      if (nextOldest >= cursorLineId) break;
      cursorLineId = nextOldest;
      fetched += page.rows.length;
    }

    return this.getCachedChronologicalRows();
  }

  getCachedChronologicalRows(): GridRow[] {
    const entries = Array.from(this.lineCache.entries()).sort((a, b) =>
      a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0,
    );
    return entries.map((e) => e[1]);
  }

  /**
   * Build the exact `liveRows.length` rows currently visible in the viewport,
   * splicing cached scrollback lines above live rows according to `viewportOffset`.
   */
  buildViewportRows(
    liveRows: readonly GridRow[],
    cols: number,
    blankRowFactory: (cols: number) => GridRow,
  ): GridRow[] {
    if (this.altScreenActive || this.viewportOffset === 0) {
      return liveRows.slice();
    }

    const rowCount = liveRows.length;
    const out: GridRow[] = new Array<GridRow>(rowCount);
    for (let v = 0; v < rowCount; v++) {
      // Distance from the bottom of the combined (scrollback + live) stream:
      // At v = 0, we want line at offsetFromBottom = viewportOffset (if < viewportOffset, live row).
      const linesAboveLiveBottom = this.viewportOffset + (rowCount - 1 - v);
      if (linesAboveLiveBottom < rowCount) {
        const liveIdx = rowCount - 1 - linesAboveLiveBottom;
        out[v] = liveRows[liveIdx] ?? blankRowFactory(cols);
      } else {
        const sbIndexFromBottom = linesAboveLiveBottom - rowCount;
        const row = this.getLineByOffsetFromBottom(sbIndexFromBottom);
        out[v] = row ?? blankRowFactory(cols);
      }
    }
    return out;
  }

  /** Get a scrollback row where 0 = newest scrollback row immediately above live row 0. */
  getLineByOffsetFromBottom(offsetFromBottom: number): GridRow | undefined {
    if (this.newestLineId === null || offsetFromBottom < 0) return undefined;
    const targetId = this.newestLineId - BigInt(offsetFromBottom);
    return this.lineCache.get(targetId);
  }

  private oldestCachedLineId(): bigint | null {
    let min: bigint | null = null;
    for (const id of this.lineCache.keys()) {
      if (min === null || id < min) min = id;
    }
    return min;
  }

  private hasCachedRange(startFromBottom: number, endFromBottom: number): boolean {
    if (this.newestLineId === null) return false;
    for (let off = startFromBottom; off < endFromBottom; off++) {
      const id = this.newestLineId - BigInt(off);
      if (this.earliestLineId !== null && id < this.earliestLineId) break;
      if (!this.lineCache.has(id)) return false;
    }
    return true;
  }

  private async fetchRange(
    startFromBottom: number,
    endFromBottom: number,
    fetcher: ScrollbackFetcher,
  ): Promise<void> {
    const pageLimit = Math.min(
      MAX_SCROLLBACK_PAGE_ROWS,
      Math.max(DEFAULT_SCROLLBACK_PAGE_SIZE, endFromBottom - startFromBottom),
    );
    const page = await fetcher(
      { kind: "offsetFromBottom", offset: startFromBottom },
      pageLimit,
    );
    this.applyPage(page);
  }

  private evictExcessCache(): void {
    while (this.lineCache.size > MAX_CACHED_SCROLLBACK_LINES) {
      const oldestKey = this.lineCache.keys().next().value;
      if (oldestKey === undefined) break;
      this.lineCache.delete(oldestKey);
    }
  }
}
