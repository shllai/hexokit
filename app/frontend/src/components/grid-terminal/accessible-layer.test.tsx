import { act, cleanup, render, screen } from "@testing-library/react";
import { createRef } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  CellContentKind,
  CellWidth,
  DEFAULT_CELL_STYLE,
  RowFlag,
  type GridCell,
  type GridRow,
} from "@/lib/hexomux/types";
import {
  ACCESSIBLE_SYNC_INTERVAL_MS,
  AccessibleTextLayer,
  type AccessibleTextLayerHandle,
} from "./accessible-layer";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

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
  });

  it("coalesces rapid scheduleSync bursts with >=250ms trailing debounce, skips equal lines, and flushes on immediate sync", () => {
    vi.useFakeTimers();
    let currentRows = [makeRow("init-0"), makeRow("init-1")];
    const ref = createRef<AccessibleTextLayerHandle>();

    render(
      <AccessibleTextLayer
        ref={ref}
        getSnapshot={() => ({ rows: currentRows, maxVisibleRows: 4 })}
        statusMessage="Connected"
      />,
    );

    // Flush initial snapshot immediately
    act(() => {
      ref.current?.scheduleSync(true);
    });
    const log = screen.getByTestId("grid-accessible-layer");
    expect(log.children[0].textContent).toBe("init-0");

    // Rapid burst of 10 frames over 200ms should not rebuild DOM until >=250ms after last frame
    for (let i = 1; i <= 10; i++) {
      currentRows = [makeRow(`burst-${i}`), makeRow("init-1")];
      act(() => {
        ref.current?.scheduleSync(false);
        vi.advanceTimersByTime(20);
      });
    }
    expect(log.children[0].textContent).toBe("init-0");

    // Advance just short of 250ms from last call (already +20ms after 10th call)
    act(() => {
      vi.advanceTimersByTime(ACCESSIBLE_SYNC_INTERVAL_MS - 30);
    });
    expect(log.children[0].textContent).toBe("init-0");

    // Cross the trailing 250ms threshold -> updates once to latest line
    act(() => {
      vi.advanceTimersByTime(20);
    });
    expect(log.children[0].textContent).toBe("burst-10");

    // Identical lines should skip DOM node replacement (preserve same child element instance)
    const firstRowEl = log.children[0];
    currentRows = [makeRow("burst-10"), makeRow("init-1")];
    act(() => {
      ref.current?.flush();
    });
    expect(log.children[0]).toBe(firstRowEl);

    // Immediate flush updates synchronously
    currentRows = [makeRow("flushed-now"), makeRow("init-1")];
    act(() => {
      ref.current?.scheduleSync(true);
    });
    expect(log.children[0].textContent).toBe("flushed-now");
  });
});
