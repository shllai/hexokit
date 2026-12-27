import { describe, expect, it } from "vitest";
import {
  CellContentKind,
  CellWidth,
  DEFAULT_CELL_STYLE,
  RowFlag,
  type GridCell,
  type GridRow,
} from "./types";
import { findMatchesInRows, formatGridTranscript } from "./terminal-search";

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

describe("terminal-search & transcript export", () => {
  it("finds matches with case-sensitive and regex toggles and handles invalid regex safely", () => {
    const rows = [
      makeRow("Hello World"),
      makeRow("hello error"),
      makeRow("ERR-42"),
    ];

    expect(findMatchesInRows(rows, "hello", { caseSensitive: false, regex: false })).toEqual([
      { rowIndex: 0, startCol: 0, endCol: 4 },
      { rowIndex: 1, startCol: 0, endCol: 4 },
    ]);
    expect(findMatchesInRows(rows, "hello", { caseSensitive: true, regex: false })).toEqual([
      { rowIndex: 1, startCol: 0, endCol: 4 },
    ]);
    expect(findMatchesInRows(rows, "ERR-\\d+", { caseSensitive: true, regex: true })).toEqual([
      { rowIndex: 2, startCol: 0, endCol: 5 },
    ]);
    // Invalid regex never throws
    expect(findMatchesInRows(rows, "[unclosed", { caseSensitive: false, regex: true })).toEqual([]);
  });

  it("joins RowFlag.Wrapped lines cleanly and formats txt and md transcripts", () => {
    const sb = [
      makeRow("first_part_", 11, RowFlag.Wrapped),
      makeRow("second_part", 11, RowFlag.None),
    ];
    const live = [
      makeRow("prompt> ls", 11, RowFlag.None),
      makeRow("", 11, RowFlag.None),
    ];

    expect(formatGridTranscript(sb, live, "txt")).toBe("first_part_second_part\nprompt> ls\n");
    expect(formatGridTranscript(sb, live, "md")).toBe(
      "```text\nfirst_part_second_part\nprompt> ls\n```\n",
    );
  });
});
