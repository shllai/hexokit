import { afterEach, describe, expect, it, vi } from "vitest";
import { gridRowToText } from "./codec";
import {
  GridTerminalState,
  MAX_HYPERLINK_ENTRIES,
  SYNC_OUTPUT_SAFETY_TIMEOUT_MS,
} from "./grid-state";
import {
  CellContentKind,
  CellWidth,
  DEFAULT_CELL_STYLE,
  Opcode,
  RowFlag,
  TerminalMode,
  type GridCell,
  type GridRow,
  type GridSnapshotMsg,
  type GridUpdateMsg,
} from "./types";

function makeRow(text: string, cols = 10): GridRow {
  const cells: GridCell[] = [];
  for (let i = 0; i < cols; i++) {
    const ch = i < text.length ? text.charCodeAt(i) : 0;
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

function makeSnapshot(opts: {
  terminalId?: bigint;
  incarnation?: bigint;
  frameSeq?: bigint;
  cols?: number;
  rows?: number;
  modes?: number;
  lines?: string[];
}): GridSnapshotMsg {
  const cols = opts.cols ?? 10;
  const rows = opts.rows ?? 3;
  const lines = opts.lines ?? [];
  const rowsData: GridRow[] = [];
  for (let i = 0; i < rows; i++) {
    rowsData.push(makeRow(lines[i] ?? "", cols));
  }
  return {
    opcode: Opcode.GridSnapshot,
    ref: { terminalId: opts.terminalId ?? 1n, incarnation: opts.incarnation ?? 1n },
    frameSeq: opts.frameSeq ?? 1n,
    cols,
    rows,
    screen: "normal",
    cursor: { col: 0, row: 0, visible: true, shape: "block", blinking: true },
    modes: opts.modes ?? 0,
    title: "shell",
    scrollbackLines: 0,
    rowsData,
  };
}

function makeUpdate(opts: {
  terminalId?: bigint;
  incarnation?: bigint;
  baseSeq: bigint;
  frameSeq: bigint;
  cols?: number;
  rows?: number;
  modes?: number;
  dirty?: Array<{ rowIndex: number; text: string }>;
}): GridUpdateMsg {
  const cols = opts.cols ?? 10;
  const rows = opts.rows ?? 3;
  return {
    opcode: Opcode.GridUpdate,
    ref: { terminalId: opts.terminalId ?? 1n, incarnation: opts.incarnation ?? 1n },
    baseSeq: opts.baseSeq,
    frameSeq: opts.frameSeq,
    cols,
    rows,
    screen: "normal",
    cursor: { col: 1, row: 0, visible: true, shape: "block", blinking: true },
    modes: opts.modes ?? 0,
    title: null,
    scrollbackLines: 0,
    dirtyRows: (opts.dirty ?? []).map((d) => ({
      rowIndex: d.rowIndex,
      row: makeRow(d.text, cols),
    })),
  };
}

describe("GridTerminalState", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it("applies snapshots and contiguous updates and detects baseSeq gaps for resync", () => {
    const onNeedResync = vi.fn();
    const onPresent = vi.fn();
    const state = new GridTerminalState({ onNeedResync, onPresent });

    expect(state.applySnapshot(makeSnapshot({ frameSeq: 10n, lines: ["row0", "row1"] }))).toBe(true);
    expect(state.currentFrameSeq).toBe(10n);
    expect(gridRowToText(state.getPresentedFrame()!.rowsData[0])).toBe("row0");
    expect(onPresent).toHaveBeenCalledTimes(1);

    // Contiguous update
    expect(
      state.applyUpdate(makeUpdate({ baseSeq: 10n, frameSeq: 11n, dirty: [{ rowIndex: 1, text: "updated" }] })),
    ).toBe(true);
    expect(gridRowToText(state.getPresentedFrame()!.rowsData[1])).toBe("updated");

    // Gap update triggers resync once and ignores subsequent deltas
    expect(
      state.applyUpdate(makeUpdate({ baseSeq: 12n, frameSeq: 13n, dirty: [{ rowIndex: 0, text: "bad" }] })),
    ).toBe(false);
    expect(state.isOutOfSync).toBe(true);
    expect(onNeedResync).toHaveBeenCalledTimes(1);
    expect(onNeedResync).toHaveBeenCalledWith(11n);

    // Ignored while out of sync
    expect(state.applyUpdate(makeUpdate({ baseSeq: 11n, frameSeq: 12n }))).toBe(false);
    expect(gridRowToText(state.getPresentedFrame()!.rowsData[0])).toBe("row0");

    // Atomic snapshot clears outOfSync
    expect(state.applySnapshot(makeSnapshot({ frameSeq: 14n, lines: ["synced"] }))).toBe(true);
    expect(state.isOutOfSync).toBe(false);
    expect(gridRowToText(state.getPresentedFrame()!.rowsData[0])).toBe("synced");
  });

  it("stages ?2026 synchronized output until cleared and enforces 150ms safety cap", () => {
    vi.useFakeTimers();
    const onPresent = vi.fn();
    const state = new GridTerminalState({ onPresent });

    state.applySnapshot(makeSnapshot({ frameSeq: 1n, lines: ["stable"] }));
    expect(onPresent).toHaveBeenCalledTimes(1);

    // Begin ?2026 sync batch — updates must stay staged
    state.applyUpdate(
      makeUpdate({
        baseSeq: 1n,
        frameSeq: 2n,
        modes: TerminalMode.SynchronizedOutput,
        dirty: [{ rowIndex: 0, text: "torn-1" }],
      }),
    );
    expect(state.isSynchronizedPending).toBe(true);
    expect(gridRowToText(state.getPresentedFrame()!.rowsData[0])).toBe("stable");
    expect(onPresent).toHaveBeenCalledTimes(1);

    // End ?2026 clears sync and presents merged result
    state.applyUpdate(
      makeUpdate({
        baseSeq: 2n,
        frameSeq: 3n,
        modes: 0,
        dirty: [{ rowIndex: 1, text: "final-2" }],
      }),
    );
    expect(state.isSynchronizedPending).toBe(false);
    expect(onPresent).toHaveBeenCalledTimes(2);
    expect(gridRowToText(state.getPresentedFrame()!.rowsData[0])).toBe("torn-1");
    expect(gridRowToText(state.getPresentedFrame()!.rowsData[1])).toBe("final-2");

    // Wedged ?2026 triggers 150ms safety deadline
    state.applyUpdate(
      makeUpdate({
        baseSeq: 3n,
        frameSeq: 4n,
        modes: TerminalMode.SynchronizedOutput,
        dirty: [{ rowIndex: 0, text: "safety" }],
      }),
    );
    expect(gridRowToText(state.getPresentedFrame()!.rowsData[0])).toBe("torn-1");
    vi.advanceTimersByTime(SYNC_OUTPUT_SAFETY_TIMEOUT_MS);
    expect(gridRowToText(state.getPresentedFrame()!.rowsData[0])).toBe("safety");
    expect(state.isSynchronizedPending).toBe(false);
    state.dispose();
  });

  it("deduplicates ordered terminalEvents by monotonic eventSeq per incarnation", () => {
    const state = new GridTerminalState();
    state.applySnapshot(makeSnapshot({ terminalId: 5n, incarnation: 2n, frameSeq: 1n }));

    expect(state.applyTerminalEvent(5n, 2n, 1n, { type: "bell" })).toBe(true);
    expect(state.applyTerminalEvent(5n, 2n, 1n, { type: "bell" })).toBe(false);
    expect(state.applyTerminalEvent(5n, 2n, 2n, { type: "hyperlinkDefine", hyperlinkId: 10, uri: "https://example.com" })).toBe(true);
    expect(state.applyTerminalEvent(5n, 2n, 2n, { type: "hyperlinkDefine", hyperlinkId: 10, uri: "https://evil.com" })).toBe(false);
    expect(state.getHyperlink(10)?.uri).toBe("https://example.com");

    // Stale incarnation ignored
    expect(state.applyTerminalEvent(5n, 1n, 99n, { type: "bell" })).toBe(false);

    // Advancing incarnation resets eventSeq & hyperlink table
    expect(state.applyTerminalEvent(5n, 3n, 1n, { type: "bell" })).toBe(true);
    expect(state.getHyperlink(10)).toBeUndefined();
  });

  it("evicts oldest hyperlink entries beyond MAX_HYPERLINK_ENTRIES", () => {
    const state = new GridTerminalState();
    state.applySnapshot(makeSnapshot({ terminalId: 1n, incarnation: 1n, frameSeq: 1n }));

    for (let i = 1; i <= MAX_HYPERLINK_ENTRIES + 5; i++) {
      state.applyTerminalEvent(1n, 1n, BigInt(i), {
        type: "hyperlinkDefine",
        hyperlinkId: i,
        uri: `https://example.com/${i}`,
      });
    }
    expect(state.hyperlinkCount).toBe(MAX_HYPERLINK_ENTRIES);
    expect(state.getHyperlink(1)).toBeUndefined();
    expect(state.getHyperlink(MAX_HYPERLINK_ENTRIES + 5)?.uri).toBe(
      `https://example.com/${MAX_HYPERLINK_ENTRIES + 5}`,
    );
  });
});
