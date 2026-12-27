import { describe, expect, it } from "vitest";
import {
  CellContentKind,
  CellWidth,
  DEFAULT_CELL_STYLE,
  RowFlag,
  type GridCell,
  type GridRow,
} from "@/lib/hexomux/types";
import {
  extractSelectedText,
  selectLogicalLineAt,
  selectWordAt,
} from "./selection";

function makeRow(text: string, cols = 12, flags: number = RowFlag.None): GridRow {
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
  return { flags, cells };
}

describe("selection", () => {
  it("selects words, wrapped logical lines, and extracts text joining soft wraps", () => {
    const rows = [
      makeRow("hello world ", 12, RowFlag.None),
      makeRow("wrapped_part", 12, RowFlag.Wrapped),
      makeRow("_tail       ", 12, RowFlag.None),
    ];
    const getRow = (r: number) => rows[r];

    const wordSel = selectWordAt(rows[0], 0, 7);
    expect(extractSelectedText(getRow, wordSel)).toBe("world");

    const lineSel = selectLogicalLineAt(getRow, 0, 2, 2);
    expect(lineSel).toEqual({
      anchor: { absRow: 1, col: 0 },
      focus: { absRow: 2, col: 11 },
    });
    expect(extractSelectedText(getRow, lineSel)).toBe("wrapped_part_tail");

    // Reverse drag selection normalizes cleanly
    expect(
      extractSelectedText(getRow, {
        anchor: { absRow: 0, col: 4 },
        focus: { absRow: 0, col: 0 },
      }),
    ).toBe("hello");
  });
});
