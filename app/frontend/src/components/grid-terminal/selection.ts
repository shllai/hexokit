import { CellContentKind, CellWidth, RowFlag, type GridCell, type GridRow } from "@/lib/hexomux/types";

export interface GridPoint {
  absRow: number;
  col: number;
}

export interface GridSelection {
  anchor: GridPoint;
  focus: GridPoint;
}

export interface NormalizedSelection {
  start: GridPoint;
  end: GridPoint;
}

export function normalizeSelection(sel: GridSelection | null): NormalizedSelection | null {
  if (!sel) return null;
  const { anchor, focus } = sel;
  if (
    anchor.absRow < focus.absRow ||
    (anchor.absRow === focus.absRow && anchor.col <= focus.col)
  ) {
    return { start: anchor, end: focus };
  }
  return { start: focus, end: anchor };
}

export function selectionForViewportRow(
  sel: NormalizedSelection | null,
  absRow: number,
  cols: number,
): { startCol: number; endCol: number } | null {
  if (!sel || cols <= 0) return null;
  if (absRow < sel.start.absRow || absRow > sel.end.absRow) return null;
  const startCol = absRow === sel.start.absRow ? sel.start.col : 0;
  const endCol = absRow === sel.end.absRow ? sel.end.col : cols - 1;
  if (endCol < startCol) return null;
  return {
    startCol: Math.max(0, startCol),
    endCol: Math.min(cols - 1, endCol),
  };
}

function cellChar(cell: GridCell | undefined): string {
  if (!cell) return "";
  if (cell.width === CellWidth.SpacerTail || cell.width === CellWidth.SpacerHead) return "";
  switch (cell.contentKind) {
    case CellContentKind.Empty:
      return " ";
    case CellContentKind.ASCII:
    case CellContentKind.Rune:
      return String.fromCodePoint(cell.charCode);
    case CellContentKind.Grapheme:
      return cell.grapheme;
  }
}

const WORD_CHAR_RE = /^[\p{L}\p{N}_./:-]$/u;

function isWordCell(row: GridRow, col: number): boolean {
  const cell = row.cells[col];
  if (!cell) return false;
  if (cell.width === CellWidth.SpacerTail || cell.width === CellWidth.SpacerHead) {
    // Inherit wordness from adjacent wide cell
    return true;
  }
  if (cell.contentKind === CellContentKind.Empty) return false;
  const ch = cellChar(cell);
  return WORD_CHAR_RE.test(ch);
}

export function selectWordAt(
  row: GridRow | undefined,
  absRow: number,
  col: number,
): GridSelection | null {
  if (!row || row.cells.length === 0) return null;
  const maxCol = row.cells.length - 1;
  let c = Math.max(0, Math.min(maxCol, col));
  if (row.cells[c]?.width === CellWidth.SpacerTail && c > 0) {
    c--;
  }

  const targetIsWord = isWordCell(row, c);
  if (!targetIsWord && row.cells[c]?.contentKind === CellContentKind.Empty) {
    return { anchor: { absRow, col: c }, focus: { absRow, col: c } };
  }

  let startCol = c;
  while (startCol > 0 && isWordCell(row, startCol - 1) === targetIsWord) {
    if (row.cells[startCol - 1]?.contentKind === CellContentKind.Empty && targetIsWord) break;
    startCol--;
  }
  let endCol = c;
  while (endCol < maxCol && isWordCell(row, endCol + 1) === targetIsWord) {
    if (row.cells[endCol + 1]?.contentKind === CellContentKind.Empty && targetIsWord) break;
    endCol++;
  }

  return {
    anchor: { absRow, col: startCol },
    focus: { absRow, col: endCol },
  };
}

export function selectLogicalLineAt(
  getRow: (absRow: number) => GridRow | undefined,
  minAbsRow: number,
  maxAbsRow: number,
  absRow: number,
): GridSelection | null {
  const row = getRow(absRow);
  if (!row || row.cells.length === 0) return null;

  let startRow = absRow;
  while (startRow > minAbsRow) {
    const prev = getRow(startRow - 1);
    if (!prev || (prev.flags & RowFlag.Wrapped) === 0) break;
    startRow--;
  }

  let endRow = absRow;
  while (endRow < maxAbsRow) {
    const cur = getRow(endRow);
    if (!cur || (cur.flags & RowFlag.Wrapped) === 0) break;
    endRow++;
  }

  const endRowObj = getRow(endRow);
  const endCols = endRowObj ? Math.max(0, endRowObj.cells.length - 1) : 0;
  return {
    anchor: { absRow: startRow, col: 0 },
    focus: { absRow: endRow, col: endCols },
  };
}

export function extractSelectedText(
  getRow: (absRow: number) => GridRow | undefined,
  sel: GridSelection | null,
): string {
  const norm = normalizeSelection(sel);
  if (!norm) return "";

  const lines: string[] = [];
  let currentLine = "";

  for (let absRow = norm.start.absRow; absRow <= norm.end.absRow; absRow++) {
    const row = getRow(absRow);
    if (!row) {
      if (currentLine) {
        lines.push(currentLine.replace(/\s+$/u, ""));
        currentLine = "";
      }
      if (absRow < norm.end.absRow) lines.push("");
      continue;
    }

    const colFrom = absRow === norm.start.absRow ? Math.max(0, norm.start.col) : 0;
    const colTo =
      absRow === norm.end.absRow
        ? Math.min(row.cells.length - 1, norm.end.col)
        : row.cells.length - 1;

    let slice = "";
    for (let c = colFrom; c <= colTo; c++) {
      slice += cellChar(row.cells[c]);
    }

    const isWrapped = (row.flags & RowFlag.Wrapped) !== 0 && absRow < norm.end.absRow;
    currentLine += slice;
    if (!isWrapped) {
      lines.push(currentLine.replace(/\s+$/u, ""));
      currentLine = "";
    }
  }
  if (currentLine) {
    lines.push(currentLine.replace(/\s+$/u, ""));
  }
  return lines.join("\n");
}
