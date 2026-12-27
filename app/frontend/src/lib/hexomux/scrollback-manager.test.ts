import { describe, expect, it, vi } from "vitest";
import {
  CellContentKind,
  CellWidth,
  DEFAULT_CELL_STYLE,
  Opcode,
  RowFlag,
  ScrollbackPageFlag,
  type GridCell,
  type GridRow,
  type ScrollbackPageMsg,
} from "./types";
import { ScrollbackManager } from "./scrollback-manager";

function makeRow(label: string, cols = 10): GridRow {
  const cells: GridCell[] = [];
  for (let i = 0; i < cols; i++) {
    const ch = i < label.length ? label.charCodeAt(i) : 0;
    cells.push({
      contentKind: ch ? CellContentKind.ASCII : CellContentKind.Empty,
      charCode: ch,
      grapheme: "",
      width: CellWidth.Normal,
      style: DEFAULT_CELL_STYLE,
    });
  }
  return { flags: RowFlag.None, cells };
}

function makePage(opts: {
  totalLines: number;
  offsetFromBottom: number;
  historyEpoch?: bigint;
  earliestLineId?: bigint;
  firstLineId: bigint;
  flags?: number;
  labels: string[];
}): ScrollbackPageMsg {
  return {
    opcode: Opcode.ScrollbackPage,
    ref: { terminalId: 1n, incarnation: 1n },
    totalLines: opts.totalLines,
    offsetFromBottom: opts.offsetFromBottom,
    historyEpoch: opts.historyEpoch ?? 1n,
    earliestLineId: opts.earliestLineId ?? 1n,
    firstLineId: opts.firstLineId,
    truncatedLines: 0n,
    flags: opts.flags ?? 0,
    cols: 10,
    rows: opts.labels.map((l) => makeRow(l)),
  };
}

describe("ScrollbackManager", () => {
  it("anchors viewport offset when scrolled up and disables scrollback on alt-screen", () => {
    const mgr = new ScrollbackManager();
    mgr.onGridState(50, false);
    mgr.scrollBy(10);
    expect(mgr.offset).toBe(10);

    // 3 new lines scroll into history -> offset stays anchored at +13
    mgr.onGridState(53, false);
    expect(mgr.offset).toBe(13);

    // Entering alt screen resets viewportOffset to 0
    mgr.onGridState(53, true);
    expect(mgr.offset).toBe(0);
    expect(mgr.scrollBy(5)).toBe(0);
  });

  it("caches pages, invalidates on historyEpoch bump, and handles AnchorEvicted", () => {
    const mgr = new ScrollbackManager();
    mgr.onGridState(10, false);

    mgr.applyPage(
      makePage({
        totalLines: 10,
        offsetFromBottom: 0,
        historyEpoch: 1n,
        firstLineId: 8n,
        labels: ["sb8", "sb9", "sb10"],
      }),
    );
    expect(mgr.cachedLineCount).toBe(3);
    expect(mgr.getLineByOffsetFromBottom(0)?.cells[2].charCode).toBe("1".charCodeAt(0)); // sb10

    // Epoch bump clears stale cached pages
    mgr.applyPage(
      makePage({
        totalLines: 5,
        offsetFromBottom: 0,
        historyEpoch: 2n,
        firstLineId: 1n,
        flags: ScrollbackPageFlag.AnchorEvicted,
        labels: ["new1"],
      }),
    );
    expect(mgr.currentHistoryEpoch).toBe(2n);
    expect(mgr.cachedLineCount).toBe(1);
    expect(mgr.getLineByOffsetFromBottom(0)?.cells[0].charCode).toBe("n".charCodeAt(0));
  });

  it("pages older lines via ensureVisibleRange and loadAllForInspection", async () => {
    const mgr = new ScrollbackManager();
    mgr.onGridState(4, false);
    mgr.scrollBy(2);

    const fetcher = vi.fn(async (anchor) => {
      if (anchor.kind === "offsetFromBottom") {
        return makePage({
          totalLines: 4,
          offsetFromBottom: 0,
          firstLineId: 3n,
          flags: ScrollbackPageFlag.HasMoreOlder,
          labels: ["sb3", "sb4"],
        });
      }
      return makePage({
        totalLines: 4,
        offsetFromBottom: 2,
        firstLineId: 1n,
        flags: 0,
        labels: ["sb1", "sb2"],
      });
    });

    await mgr.ensureVisibleRange(2, fetcher);
    const live = [makeRow("live0"), makeRow("live1")];
    const view = mgr.buildViewportRows(live, 10, (cols) => makeRow("", cols));
    expect(view[0].cells[2].charCode).toBe("3".charCodeAt(0)); // sb3
    expect(view[1].cells[2].charCode).toBe("4".charCodeAt(0)); // sb4

    const all = await mgr.loadAllForInspection(fetcher);
    expect(all).toHaveLength(4);
  });

  it("loadAllForInspection refreshes newest uncached lines after scrolling up and receiving new output", async () => {
    const mgr = new ScrollbackManager();
    mgr.onGridState(2, false);

    // Earlier scroll-up cached lines 1..2 (newestLineId = 2n)
    mgr.applyPage(
      makePage({
        totalLines: 2,
        offsetFromBottom: 0,
        firstLineId: 1n,
        flags: 0,
        labels: ["old1", "old2"],
      }),
    );

    // 2 new lines enter scrollback while scrolled up
    mgr.onGridState(4, false);

    const fetcher = vi.fn(async (anchor) => {
      if (anchor.kind === "offsetFromBottom") {
        return makePage({
          totalLines: 4,
          offsetFromBottom: 0,
          firstLineId: 3n,
          flags: ScrollbackPageFlag.HasMoreOlder,
          labels: ["new3", "new4"],
        });
      }
      return makePage({
        totalLines: 4,
        offsetFromBottom: 2,
        firstLineId: 1n,
        flags: 0,
        labels: ["old1", "old2"],
      });
    });

    const all = await mgr.loadAllForInspection(fetcher);
    expect(all).toHaveLength(4);
    expect(all.map((r) => String.fromCharCode(r.cells[0].charCode, r.cells[3].charCode))).toEqual([
      "o1",
      "o2",
      "n3",
      "n4",
    ]);
  });
});
