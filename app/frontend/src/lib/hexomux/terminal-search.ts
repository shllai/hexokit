import { buildExportFilename, downloadBlobFile } from "@/lib/terminal-export";
import { CellContentKind, CellWidth, RowFlag, type GridRow } from "./types";

export interface SearchOptions {
  caseSensitive: boolean;
  regex: boolean;
}

export interface SearchMatch {
  /** Index inside the combined chronological rows array */
  rowIndex: number;
  startCol: number;
  endCol: number;
}

interface RowTextWithColumns {
  text: string;
  /** colForChar[charIdx] = grid column index for each UTF-16 code unit in `text` */
  colForChar: number[];
}

function rowToTextWithCols(row: GridRow): RowTextWithColumns {
  let lastNonEmpty = -1;
  for (let i = 0; i < row.cells.length; i++) {
    const c = row.cells[i];
    if (c.width === CellWidth.SpacerTail || c.width === CellWidth.SpacerHead) continue;
    if (c.contentKind !== CellContentKind.Empty) {
      lastNonEmpty = i;
    }
  }
  if (lastNonEmpty < 0) {
    return { text: "", colForChar: [] };
  }

  let text = "";
  const colForChar: number[] = [];
  for (let col = 0; col <= lastNonEmpty; col++) {
    const c = row.cells[col];
    if (c.width === CellWidth.SpacerTail || c.width === CellWidth.SpacerHead) continue;
    let piece = " ";
    if (c.contentKind === CellContentKind.ASCII || c.contentKind === CellContentKind.Rune) {
      piece = String.fromCodePoint(c.charCode);
    } else if (c.contentKind === CellContentKind.Grapheme) {
      piece = c.grapheme;
    }
    text += piece;
    for (let k = 0; k < piece.length; k++) {
      colForChar.push(col);
    }
  }
  return { text, colForChar };
}

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

export function findMatchesInRows(
  rows: readonly GridRow[],
  query: string,
  options: SearchOptions,
): SearchMatch[] {
  if (!query) return [];
  let re: RegExp;
  try {
    const pattern = options.regex ? query : escapeRegExp(query);
    re = new RegExp(pattern, options.caseSensitive ? "g" : "gi");
  } catch {
    // Invalid regex behaves like no matches (matches terminal-find.ts).
    return [];
  }

  const matches: SearchMatch[] = [];
  for (let r = 0; r < rows.length; r++) {
    const row = rows[r];
    const { text, colForChar } = rowToTextWithCols(row);
    if (!text) continue;
    re.lastIndex = 0;
    let m: RegExpExecArray | null;
    while ((m = re.exec(text)) !== null) {
      const len = m[0].length;
      if (len === 0) {
        re.lastIndex++;
        continue;
      }
      const startChar = m.index;
      const endChar = startChar + len - 1;
      const startCol = colForChar[startChar] ?? 0;
      let endCol = colForChar[endChar] ?? startCol;
      if (row.cells[endCol]?.width === CellWidth.Wide) {
        endCol++;
      }
      matches.push({ rowIndex: r, startCol, endCol });
    }
  }
  return matches;
}

function rowTextPreservingTrailingOnWrap(row: GridRow, wrapped: boolean): string {
  if (!wrapped) {
    return rowToTextWithCols(row).text;
  }
  let text = "";
  for (let col = 0; col < row.cells.length; col++) {
    const c = row.cells[col];
    if (c.width === CellWidth.SpacerTail || c.width === CellWidth.SpacerHead) continue;
    if (c.contentKind === CellContentKind.Empty) text += " ";
    else if (c.contentKind === CellContentKind.ASCII || c.contentKind === CellContentKind.Rune) {
      text += String.fromCodePoint(c.charCode);
    } else if (c.contentKind === CellContentKind.Grapheme) {
      text += c.grapheme;
    }
  }
  return text;
}

export function formatGridTranscript(
  scrollbackRows: readonly GridRow[],
  liveRows: readonly GridRow[],
  format: "txt" | "md",
): string {
  const all = [...scrollbackRows, ...liveRows];
  const logicalLines: string[] = [];
  let currentLine = "";

  for (let i = 0; i < all.length; i++) {
    const row = all[i];
    const isWrapped = (row.flags & RowFlag.Wrapped) !== 0;
    currentLine += rowTextPreservingTrailingOnWrap(row, isWrapped);
    if (!isWrapped) {
      logicalLines.push(currentLine.replace(/\s+$/u, ""));
      currentLine = "";
    }
  }
  if (currentLine.length > 0) {
    logicalLines.push(currentLine.replace(/\s+$/u, ""));
  }

  while (logicalLines.length > 0 && logicalLines[logicalLines.length - 1] === "") {
    logicalLines.pop();
  }

  const body = logicalLines.join("\n");
  if (format === "txt") {
    return body ? `${body}\n` : "";
  }

  // Pick a fence longer than any backtick run inside the transcript.
  let maxTicks = 2;
  const runs = body.match(/`+/g);
  if (runs) {
    for (const r of runs) {
      if (r.length > maxTicks) maxTicks = r.length;
    }
  }
  const fence = "`".repeat(maxTicks + 1);
  return `${fence}text\n${body}\n${fence}\n`;
}

export function exportGridTranscript(
  scrollbackRows: readonly GridRow[],
  liveRows: readonly GridRow[],
  format: "txt" | "md",
  session = "grid",
  windowName = "terminal",
): string {
  const content = formatGridTranscript(scrollbackRows, liveRows, format);
  const baseName = buildExportFilename(session, windowName, new Date(), "md");
  const filename = format === "txt" ? baseName.replace(/\.md$/, ".txt") : baseName;
  const mime = format === "md" ? "text/markdown;charset=utf-8" : "text/plain;charset=utf-8";
  downloadBlobFile(filename, new Blob([content], { type: mime }));
  return filename;
}
