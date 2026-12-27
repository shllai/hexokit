import { act, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import {
  CellContentKind,
  CellWidth,
  DEFAULT_CELL_STYLE,
  RowFlag,
  type GridCell,
  type GridRow,
} from "@/lib/hexomux/types";
import { AccessibleTextLayer } from "./accessible-layer";

function makeRow(text: string, cols = 16): GridRow {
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

describe("AccessibleTextLayer", () => {
  it("renders bounded visible row nodes (<= maxVisibleRows) and announces status", () => {
    vi.useFakeTimers();
    const rows = [makeRow("line 0"), makeRow("line 1"), makeRow("line 2"), makeRow("line 3")];

    render(
      <AccessibleTextLayer
        rows={rows}
        maxVisibleRows={2}
        statusMessage="Interactive owner"
        label="Pane 1"
      />,
    );

    act(() => {
      vi.advanceTimersByTime(32);
    });

    const log = screen.getByTestId("grid-accessible-layer");
    expect(log.children).toHaveLength(2);
    expect(log.children[0].textContent).toBe("line 0");
    expect(log.children[1].textContent).toBe("line 1");
    expect(screen.getByTestId("grid-accessible-status").textContent).toBe("Interactive owner");
    vi.useRealTimers();
  });
});
