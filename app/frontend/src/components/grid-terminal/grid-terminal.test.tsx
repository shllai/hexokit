import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { Profiler } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider } from "@/contexts/theme-context";
import type {
  GridStreamCallbacks,
  GridStreamHandle,
  GridTerminalMux,
  SubscribeStreamOpts,
} from "@/lib/hexomux/grid-mux";
import {
  CellContentKind,
  CellWidth,
  DEFAULT_CELL_STYLE,
  DEFAULT_COLOR,
  Opcode,
  RowFlag,
  type GridCell,
  type GridRow,
  type GridSnapshotMsg,
  type GridUpdateMsg,
  type StreamPriority,
} from "@/lib/hexomux/types";
import { GridRendererEngine } from "@/lib/hexomux/renderer/engine";
import type { PaneRenderFrame } from "@/lib/hexomux/renderer/types-renderer";
import { ACCESSIBLE_SYNC_INTERVAL_MS } from "./accessible-layer";
import { GridTerminal } from "./grid-terminal";

function makeRow(text: string, cols = 20, hyperlinkId = 0): GridRow {
  const cells: GridCell[] = [];
  for (let i = 0; i < cols; i++) {
    const ch = i < text.length ? text.charCodeAt(i) : 0;
    cells.push({
      contentKind: ch ? CellContentKind.ASCII : CellContentKind.Empty,
      charCode: ch,
      grapheme: "",
      width: CellWidth.Normal,
      style: hyperlinkId
        ? { ...DEFAULT_CELL_STYLE, fg: DEFAULT_COLOR, hyperlinkId }
        : DEFAULT_CELL_STYLE,
    });
  }
  return { flags: RowFlag.None, cells };
}

function makeSnapshot(lines: string[], cols = 20, rows = 4, hyperlinkId = 0): GridSnapshotMsg {
  const rowsData: GridRow[] = [];
  for (let r = 0; r < rows; r++) {
    rowsData.push(makeRow(lines[r] ?? "", cols, r === 0 ? hyperlinkId : 0));
  }
  return {
    opcode: Opcode.GridSnapshot,
    ref: { terminalId: 1n, incarnation: 5n },
    frameSeq: 1n,
    cols,
    rows,
    screen: "normal",
    cursor: { col: 0, row: 0, visible: true, shape: "block", blinking: false },
    modes: 0,
    title: "test-term",
    scrollbackLines: 0,
    rowsData,
  };
}

class FakeGridMux {
  readonly subscriptions: Array<{
    opts: SubscribeStreamOpts;
    callbacks: GridStreamCallbacks;
    handle: GridStreamHandle;
    inputs: Array<{ op: string; args: unknown[] }>;
  }> = [];

  subscribe(opts: SubscribeStreamOpts, callbacks: GridStreamCallbacks = {}): GridStreamHandle {
    const inputs: Array<{ op: string; args: unknown[] }> = [];
    const sub = {
      opts,
      callbacks,
      inputs,
      handle: {
        id: this.subscriptions.length + 1,
        muxId: opts.muxId,
        terminalId: opts.terminalId,
        incarnation: 5,
        readOnly: Boolean(opts.readOnly),
        isOwner: !opts.readOnly,
        setCallbacks: (next: GridStreamCallbacks) => {
          sub.callbacks = next;
        },
        focus: () => inputs.push({ op: "focus", args: [] }),
        resync: (seq: number | bigint) => inputs.push({ op: "resync", args: [seq] }),
        setPriority: (priority: StreamPriority, maxFps?: number) =>
          inputs.push({ op: "setPriority", args: [priority, maxFps] }),
        setOffscreenPaused: () => {},
        inputText: (text: string) => {
          inputs.push({ op: "inputText", args: [text] });
          return true;
        },
        inputKey: (key: string, mods = 0, kind = "press") => {
          inputs.push({ op: "inputKey", args: [key, mods, kind] });
          return true;
        },
        inputPaste: (data: string, encoding = "utf8") => {
          inputs.push({ op: "inputPaste", args: [data, encoding] });
          return true;
        },
        inputRaw: () => true,
        inputMouse: (kind: string, btn: string, col: number, row: number) => {
          inputs.push({ op: "inputMouse", args: [kind, btn, col, row] });
          return true;
        },
        inputFocus: () => true,
        resize: (cols: number, rows: number) => {
          inputs.push({ op: "resize", args: [cols, rows] });
          return true;
        },
        scrollbackGet: async () => {
          throw new Error("no scrollback");
        },
        unsubscribe: () => inputs.push({ op: "unsubscribe", args: [] }),
      } as GridStreamHandle,
    };
    this.subscriptions.push(sub);
    return sub.handle;
  }
}

describe("<GridTerminal>", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    cleanup();
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it("gates observer inputs and supports explicit Take control handoff", () => {
    const fakeMux = new FakeGridMux();
    render(
      <ThemeProvider>
        <GridTerminal
          muxId="default"
          terminalId={1}
          readOnly={true}
          mux={fakeMux as unknown as GridTerminalMux}
        />
      </ThemeProvider>,
    );

    const sub1 = fakeMux.subscriptions[0];
    expect(sub1.opts.readOnly).toBe(true);

    act(() => {
      sub1.callbacks.onSubscribed?.({
        op: "subscribed",
        id: sub1.handle.id,
        muxId: "default",
        terminalId: 1,
        incarnation: 5,
        priority: "normal",
        effectiveMaxFps: 30,
        isOwner: false,
      });
      sub1.callbacks.onSnapshot?.(makeSnapshot(["observer-line"]));
    });
    act(() => {
      vi.advanceTimersByTime(32);
    });

    expect(screen.getByTestId("grid-observer-pill")).toBeInTheDocument();
    expect(screen.getByTestId("grid-accessible-layer").textContent).toContain("observer-line");

    // Typing as observer sends zero inputs
    const ime = screen.getByTestId("grid-ime-input");
    fireEvent.keyDown(ime, { key: "a", code: "KeyA" });
    expect(sub1.inputs.some((i) => i.op === "inputText" || i.op === "resize")).toBe(false);

    // Click Take control -> re-subscribes with takeOwnership: true
    fireEvent.click(screen.getByTestId("grid-take-control"));
    expect(fakeMux.subscriptions).toHaveLength(2);
    const sub2 = fakeMux.subscriptions[1];
    expect(sub2.opts.readOnly).toBe(false);
    expect(sub2.opts.takeOwnership).toBe(true);

    act(() => {
      sub2.callbacks.onSubscribed?.({
        op: "subscribed",
        id: sub2.handle.id,
        muxId: "default",
        terminalId: 1,
        incarnation: 5,
        priority: "high",
        effectiveMaxFps: 60,
        isOwner: true,
      });
    });

    expect(screen.queryByTestId("grid-observer-pill")).not.toBeInTheDocument();
    fireEvent.keyDown(ime, { key: "z", code: "KeyZ" });
    expect(sub2.inputs.some((i) => i.op === "inputText" && i.args[0] === "z")).toBe(true);
  });

  it("deduplicates ordered events, prompts for OSC 52 consent, drives OSC 9;4 progress, and blocks unsafe OSC 8 URLs", async () => {
    const fakeMux = new FakeGridMux();
    const onBell = vi.fn();
    const writeTextSpy = vi.fn(async () => {});
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText: writeTextSpy },
    });
    const openSpy = vi.spyOn(window, "open").mockImplementation(() => null);
    let capturedProvider: (() => PaneRenderFrame | null) | null = null;
    vi.spyOn(GridRendererEngine.prototype, "registerPane").mockImplementation((_id, provider) => {
      capturedProvider = provider;
      return () => {};
    });

    render(
      <ThemeProvider>
        <GridTerminal
          muxId="default"
          terminalId={1}
          findOpen={true}
          onBell={onBell}
          mux={fakeMux as unknown as GridTerminalMux}
        />
      </ThemeProvider>,
    );

    const sub = fakeMux.subscriptions[0];
    act(() => {
      sub.callbacks.onSubscribed?.({
        op: "subscribed",
        id: sub.handle.id,
        muxId: "default",
        terminalId: 1,
        incarnation: 5,
        priority: "high",
        effectiveMaxFps: 60,
        isOwner: true,
      });
      sub.callbacks.onSnapshot?.(makeSnapshot(["ClickEvilLink", "find-target"], 20, 4, 77));
      // Bell event seq=1 and duplicate seq=1
      sub.callbacks.onTerminalEvent?.({
        op: "terminalEvent",
        id: sub.handle.id,
        terminalId: 1,
        incarnation: 5,
        eventSeq: 1,
        event: { type: "bell" },
      });
      sub.callbacks.onTerminalEvent?.({
        op: "terminalEvent",
        id: sub.handle.id,
        terminalId: 1,
        incarnation: 5,
        eventSeq: 1,
        event: { type: "bell" },
      });
      // Progress seq=2
      sub.callbacks.onTerminalEvent?.({
        op: "terminalEvent",
        id: sub.handle.id,
        terminalId: 1,
        incarnation: 5,
        eventSeq: 2,
        event: { type: "progress", state: "normal", percent: 65 },
      });
      // Unsafe OSC 8 hyperlink seq=3
      sub.callbacks.onTerminalEvent?.({
        op: "terminalEvent",
        id: sub.handle.id,
        terminalId: 1,
        incarnation: 5,
        eventSeq: 3,
        event: { type: "hyperlinkDefine", hyperlinkId: 77, uri: "javascript:alert(1)" },
      });
      // OSC 52 clipboardSet seq=4
      sub.callbacks.onTerminalEvent?.({
        op: "terminalEvent",
        id: sub.handle.id,
        terminalId: 1,
        incarnation: 5,
        eventSeq: 4,
        event: {
          type: "clipboardSet",
          target: "clipboard",
          dataBase64: btoa("copied-secret"),
        },
      });
      vi.advanceTimersByTime(32);
    });

    expect(onBell).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId("grid-terminal-progress")).toHaveAttribute("data-progress-value", "65");

    // Clipboard consent bar shown; clipboard not written yet
    expect(screen.getByTestId("grid-clipboard-consent-bar")).toBeInTheDocument();
    expect(writeTextSpy).not.toHaveBeenCalled();

    // Allow once writes clipboard
    await act(async () => {
      fireEvent.click(screen.getByTestId("grid-clipboard-allow-once"));
    });
    expect(writeTextSpy).toHaveBeenCalledWith("copied-secret");

    // Hover and click unsafe OSC 8 link -> blocked, window.open never called
    const vp = screen.getByTestId("grid-terminal-viewport");
    vi.spyOn(vp, "getBoundingClientRect").mockReturnValue({
      left: 0,
      top: 0,
      right: 400,
      bottom: 200,
      width: 400,
      height: 200,
      x: 0,
      y: 0,
      toJSON: () => {},
    });
    fireEvent.mouseMove(vp, { clientX: 4, clientY: 4 });
    expect(screen.getByTestId("grid-blocked-link-badge")).toBeInTheDocument();
    expect((capturedProvider as (() => PaneRenderFrame | null) | null)?.()?.hoveredHyperlinkId).toBe(77);
    fireEvent.mouseDown(vp, { button: 0, clientX: 4, clientY: 4 });
    expect(screen.getByTestId("grid-blocked-link-toast")).toBeInTheDocument();
    expect(openSpy).not.toHaveBeenCalled();

    // Find bar matches live grid row
    const findInput = screen.getByLabelText("Find query");
    await act(async () => {
      fireEvent.change(findInput, { target: { value: "find-target" } });
    });
    expect(screen.getByLabelText("Match count").textContent).toBe("1/1");
  });

  it("incurs zero React re-renders on live GRID_UPDATE ticks while painting canvas and updating IME position imperatively", () => {
    const fakeMux = new FakeGridMux();
    const requestRenderSpy = vi.spyOn(GridRendererEngine.prototype, "requestRender");
    const onRender = vi.fn();

    render(
      <ThemeProvider>
        <Profiler id="grid-term" onRender={onRender}>
          <GridTerminal
            muxId="default"
            terminalId={1}
            priority="high"
            focused={true}
            mux={fakeMux as unknown as GridTerminalMux}
          />
        </Profiler>
      </ThemeProvider>,
    );

    const sub = fakeMux.subscriptions[0];
    act(() => {
      sub.callbacks.onSubscribed?.({
        op: "subscribed",
        id: sub.handle.id,
        muxId: "default",
        terminalId: 1,
        incarnation: 5,
        priority: "high",
        effectiveMaxFps: 60,
        isOwner: true,
      });
      sub.callbacks.onSnapshot?.(makeSnapshot(["boot-line"]));
    });

    // Clear initial mount/subscription render counts
    onRender.mockClear();
    requestRenderSpy.mockClear();

    // Send 20 consecutive GRID_UPDATE ticks (moving cursor each tick)
    act(() => {
      for (let seq = 2; seq <= 21; seq++) {
        const upd: GridUpdateMsg = {
          opcode: Opcode.GridUpdate,
          ref: { terminalId: 1n, incarnation: 5n },
          baseSeq: BigInt(seq - 1),
          frameSeq: BigInt(seq),
          cols: 20,
          rows: 4,
          screen: "normal",
          cursor: { col: seq - 1, row: 1, visible: true, shape: "block", blinking: false },
          modes: 0,
          title: null,
          scrollbackLines: 0,
          dirtyRows: [{ rowIndex: 1, row: makeRow(`tick-${seq}`) }],
        };
        sub.callbacks.onUpdate?.(upd);
      }
    });

    // Zero React reconciliations during live stream ticks
    expect(onRender).not.toHaveBeenCalled();
    // Shared renderer was scheduled for every frame
    expect(requestRenderSpy).toHaveBeenCalledTimes(20);
    // Hidden IME textarea anchor updated imperatively without React re-render
    const ime = screen.getByTestId("grid-ime-input");
    expect(ime.style.left).not.toBe("0px");
    expect(ime.style.top).not.toBe("0px");

    // After >=250ms trailing debounce, accessible layer catches up to tick-21
    act(() => {
      vi.advanceTimersByTime(ACCESSIBLE_SYNC_INTERVAL_MS + 10);
    });
    expect(screen.getByTestId("grid-accessible-layer").textContent).toContain("tick-21");
  });

  it("updates priority and focus dynamically via stream handle without re-subscribing", () => {
    const fakeMux = new FakeGridMux();
    const { rerender } = render(
      <ThemeProvider>
        <GridTerminal
          muxId="default"
          terminalId={1}
          priority="normal"
          focused={false}
          mux={fakeMux as unknown as GridTerminalMux}
        />
      </ThemeProvider>,
    );

    expect(fakeMux.subscriptions).toHaveLength(1);
    const sub = fakeMux.subscriptions[0];
    expect(sub.opts.priority).toBe("normal");

    rerender(
      <ThemeProvider>
        <GridTerminal
          muxId="default"
          terminalId={1}
          priority="high"
          focused={true}
          mux={fakeMux as unknown as GridTerminalMux}
        />
      </ThemeProvider>,
    );

    // Must not unsubscribe or open a second subscription
    expect(fakeMux.subscriptions).toHaveLength(1);
    expect(sub.inputs.some((i) => i.op === "unsubscribe")).toBe(false);
    expect(sub.inputs).toContainEqual({ op: "setPriority", args: ["high", undefined] });
    expect(sub.inputs).toContainEqual({ op: "focus", args: [] });
  });
});
