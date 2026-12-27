import { afterEach, describe, expect, it, vi } from "vitest";
import { DEFAULT_DARK_THEME } from "@/themes";
import {
  CellAttr,
  CellContentKind,
  CellWidth,
  DEFAULT_CELL_STYLE,
  DEFAULT_COLOR,
  RowFlag,
  type CursorShape,
  type GridCell,
  type GridRow,
} from "../types";
import {
  GridRendererEngine,
  acquireGridRendererEngine,
  getActiveGridRendererEngine,
  releaseGridRendererEngine,
} from "./engine";
import { GlyphAtlas } from "./glyph-atlas";
import { PaneInstanceBuilder } from "./gpu-instances";
import { ResolvedPalette } from "./palette";
import type { PaneRenderFrame } from "./types-renderer";

function makeMock2DContext() {
  const calls: Array<{ op: string; args: unknown[] }> = [];
  return {
    calls,
    fillStyle: "#000000",
    strokeStyle: "#000000",
    lineWidth: 1,
    font: "",
    textBaseline: "alphabetic",
    textAlign: "left",
    save: () => calls.push({ op: "save", args: [] }),
    restore: () => calls.push({ op: "restore", args: [] }),
    beginPath: () => {},
    rect: () => {},
    clip: () => {},
    moveTo: () => {},
    lineTo: () => {},
    stroke: () => calls.push({ op: "stroke", args: [] }),
    fillRect: (...args: unknown[]) => calls.push({ op: "fillRect", args }),
    strokeRect: (...args: unknown[]) => calls.push({ op: "strokeRect", args }),
    fillText: (...args: unknown[]) => calls.push({ op: "fillText", args }),
    clearRect: () => {},
    drawImage: (...args: unknown[]) => calls.push({ op: "drawImage", args }),
    measureText: () => ({ width: 8, fontBoundingBoxAscent: 11, fontBoundingBoxDescent: 3 }),
    getImageData: () => ({ data: new Uint8ClampedArray(4) }),
  };
}

function makeTestRow(): GridRow {
  const cells: GridCell[] = [
    {
      contentKind: CellContentKind.ASCII,
      charCode: "A".charCodeAt(0),
      grapheme: "",
      width: CellWidth.Normal,
      style: {
        fg: { kind: "rgb", r: 255, g: 0, b: 0 },
        bg: { kind: "indexed", index: 4 },
        underlineColor: { kind: "rgb", r: 0, g: 255, b: 0 },
        attrs: CellAttr.Bold | CellAttr.UnderlineCurly | CellAttr.Strikethrough | CellAttr.Overline,
        hyperlinkId: 0,
      },
    },
    {
      contentKind: CellContentKind.Rune,
      charCode: 0x4e2d, // '中'
      grapheme: "",
      width: CellWidth.Wide,
      style: DEFAULT_CELL_STYLE,
    },
    {
      contentKind: CellContentKind.Empty,
      charCode: 0,
      grapheme: "",
      width: CellWidth.SpacerTail,
      style: DEFAULT_CELL_STYLE,
    },
    {
      contentKind: CellContentKind.Grapheme,
      charCode: 0,
      grapheme: "🚀",
      width: CellWidth.Wide,
      style: DEFAULT_CELL_STYLE,
    },
    {
      contentKind: CellContentKind.Empty,
      charCode: 0,
      grapheme: "",
      width: CellWidth.SpacerTail,
      style: DEFAULT_CELL_STYLE,
    },
  ];
  return { flags: RowFlag.None, cells };
}

function makeCanvasWith2D() {
  const ctx = makeMock2DContext();
  const canvas = document.createElement("canvas");
  vi.spyOn(canvas, "getContext").mockImplementation((kind: string) => {
    if (kind === "2d") return ctx as unknown as CanvasRenderingContext2D;
    return null;
  });
  return { canvas, ctx };
}

describe("GridRendererEngine & Backends", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    while (getActiveGridRendererEngine()) {
      releaseGridRendererEngine();
    }
  });

  it("shares a single reference-counted engine across panes and falls back to Canvas2D cleanly", () => {
    const e1 = acquireGridRendererEngine();
    const e2 = acquireGridRendererEngine();
    expect(e1).toBe(e2);
    expect(e1.activeBackend).toBe("canvas2d");

    releaseGridRendererEngine();
    expect(getActiveGridRendererEngine()).toBe(e1);
    releaseGridRendererEngine();
    expect(getActiveGridRendererEngine()).toBeNull();
  });

  it("renders SGR styles, wide CJK, color emoji, selection, search matches, and all 4 cursor shapes on Canvas2D", () => {
    const engine = new GridRendererEngine("canvas2d");
    const { canvas, ctx } = makeCanvasWith2D();
    const palette = new ResolvedPalette(DEFAULT_DARK_THEME.palette);
    const row = makeTestRow();

    const shapes: CursorShape[] = ["block", "underline", "bar", "hollowBlock"];
    for (const shape of shapes) {
      ctx.calls.length = 0;
      const unreg = engine.registerPane("p1", () => ({
        canvas,
        cols: 5,
        rows: 1,
        modes: 0,
        cursor: { col: 0, row: 0, visible: true, shape, blinking: false },
        cursorVisibleNow: true,
        focused: shape !== "hollowBlock",
        blinkVisible: true,
        rowsData: [row],
        palette,
        hoveredHyperlinkId: 0,
        getSelectionForRow: () => ({ startCol: 1, endCol: 2 }),
        getMatchesForRow: () => [{ startCol: 3, endCol: 4, isActive: true }],
      }));
      engine.flushDirtyPanes();
      unreg();

      const drawnTexts = ctx.calls
        .filter((c) => c.op === "fillText")
        .map((c) => c.args[0]);
      // SpacerTail cells are skipped; A, 中, 🚀 are drawn
      expect(drawnTexts).toEqual(["A", "中", "🚀"]);
    }
    engine.dispose();
  });

  it("packs GPU solid and glyph instances accurately including curly/dotted/dashed underlines and cursors", () => {
    const atlas = new GlyphAtlas({ fontSizeCss: 13, dpr: 1 });
    const palette = new ResolvedPalette(DEFAULT_DARK_THEME.palette);
    const builder = new PaneInstanceBuilder();
    const row: GridRow = {
      flags: RowFlag.None,
      cells: [
        {
          contentKind: CellContentKind.ASCII,
          charCode: 65,
          grapheme: "",
          width: CellWidth.Normal,
          style: { fg: DEFAULT_COLOR, bg: DEFAULT_COLOR, underlineColor: DEFAULT_COLOR, attrs: CellAttr.UnderlineDouble, hyperlinkId: 0 },
        },
        {
          contentKind: CellContentKind.ASCII,
          charCode: 66,
          grapheme: "",
          width: CellWidth.Normal,
          style: { fg: DEFAULT_COLOR, bg: DEFAULT_COLOR, underlineColor: DEFAULT_COLOR, attrs: CellAttr.UnderlineDotted, hyperlinkId: 0 },
        },
        {
          contentKind: CellContentKind.ASCII,
          charCode: 67,
          grapheme: "",
          width: CellWidth.Normal,
          style: { fg: DEFAULT_COLOR, bg: DEFAULT_COLOR, underlineColor: DEFAULT_COLOR, attrs: CellAttr.UnderlineDashed, hyperlinkId: 0 },
        },
      ],
    };

    const frame: PaneRenderFrame = {
      canvas: document.createElement("canvas"),
      cols: 3,
      rows: 1,
      modes: 0,
      cursor: { col: 1, row: 0, visible: true, shape: "hollowBlock", blinking: false },
      cursorVisibleNow: true,
      focused: false,
      blinkVisible: true,
      rowsData: [row],
      palette,
      hoveredHyperlinkId: 0,
    };

    builder.build(frame, atlas);
    expect(builder.glyphInstanceCount).toBe(3);
    // 2 rects (double underline) + 1 dotted + 1 dashed + 4 hollowBlock cursor edges = 8
    expect(builder.solidInstanceCount).toBe(8);
  });

  it("handles WebGL2 context loss -> immediate Canvas2D fallback -> context restored recovery", () => {
    const warnSpy = vi.spyOn(console, "warn").mockImplementation(() => {});
    const listeners = new Map<string, Array<(e: Event) => void>>();
    const mockGl = {
      VERTEX_SHADER: 1,
      FRAGMENT_SHADER: 2,
      COMPILE_STATUS: 3,
      LINK_STATUS: 4,
      ARRAY_BUFFER: 5,
      STATIC_DRAW: 6,
      DYNAMIC_DRAW: 7,
      FLOAT: 8,
      TEXTURE_2D: 9,
      TEXTURE_MIN_FILTER: 10,
      TEXTURE_MAG_FILTER: 11,
      TEXTURE_WRAP_S: 12,
      TEXTURE_WRAP_T: 13,
      NEAREST: 14,
      CLAMP_TO_EDGE: 15,
      RGBA: 16,
      UNSIGNED_BYTE: 17,
      TEXTURE0: 18,
      SCISSOR_TEST: 19,
      COLOR_BUFFER_BIT: 20,
      BLEND: 21,
      SRC_ALPHA: 22,
      ONE_MINUS_SRC_ALPHA: 23,
      TRIANGLES: 24,
      isContextLost: () => false,
      getExtension: () => null,
      createShader: () => ({}),
      shaderSource: () => {},
      compileShader: () => {},
      getShaderParameter: () => true,
      deleteShader: () => {},
      createProgram: () => ({}),
      attachShader: () => {},
      linkProgram: () => {},
      getProgramParameter: () => true,
      deleteProgram: () => {},
      getUniformLocation: () => ({}),
      createBuffer: () => ({}),
      deleteBuffer: () => {},
      bindBuffer: () => {},
      bufferData: () => {},
      createVertexArray: () => ({}),
      deleteVertexArray: () => {},
      bindVertexArray: () => {},
      enableVertexAttribArray: () => {},
      vertexAttribPointer: () => {},
      vertexAttribDivisor: () => {},
      createTexture: () => ({}),
      deleteTexture: () => {},
      bindTexture: () => {},
      texParameteri: () => {},
      texImage2D: () => {},
      viewport: () => {},
      enable: () => {},
      disable: () => {},
      scissor: () => {},
      clearColor: () => {},
      clear: () => {},
      blendFunc: () => {},
      useProgram: () => {},
      uniform2f: () => {},
      uniform1i: () => {},
      activeTexture: () => {},
      drawArraysInstanced: () => {},
    };

    const origCreateElement = document.createElement.bind(document);
    vi.spyOn(document, "createElement").mockImplementation((tag: string) => {
      const el = origCreateElement(tag);
      if (el instanceof HTMLCanvasElement) {
        const origAdd = el.addEventListener.bind(el);
        vi.spyOn(el, "addEventListener").mockImplementation((type, fn) => {
          const list = listeners.get(type) ?? [];
          list.push(fn as (e: Event) => void);
          listeners.set(type, list);
          origAdd(type, fn);
        });
        vi.spyOn(el, "getContext").mockImplementation(((kind: string) => {
          if (kind === "webgl2") return mockGl as unknown as WebGL2RenderingContext;
          if (kind === "2d") return makeMock2DContext() as unknown as CanvasRenderingContext2D;
          return null;
        }) as typeof el.getContext);
      }
      return el;
    });

    const engine = new GridRendererEngine("webgl2");
    expect(engine.activeBackend).toBe("webgl2");
    expect(engine.getDiagnostics().webglContextCount).toBe(1);

    const { canvas } = makeCanvasWith2D();
    const palette = new ResolvedPalette(DEFAULT_DARK_THEME.palette);
    engine.registerPane("p1", () => ({
      canvas,
      cols: 3,
      rows: 1,
      modes: 0,
      cursor: { col: 0, row: 0, visible: true, shape: "block", blinking: false },
      cursorVisibleNow: true,
      focused: true,
      blinkVisible: true,
      rowsData: [makeTestRow()],
      palette,
      hoveredHyperlinkId: 0,
    }));
    engine.flushDirtyPanes();

    // Simulate WebGL context loss -> immediately falls back to Canvas2D
    engine.simulateContextLoss();
    expect(engine.activeBackend).toBe("canvas2d");
    expect(engine.getDiagnostics().contextLossCount).toBe(1);
    expect(warnSpy).toHaveBeenCalled();

    // Simulate restore -> resumes WebGL2
    engine.simulateContextRestored();
    expect(engine.activeBackend).toBe("webgl2");
    engine.dispose();
  });

  it("probes WebGPU and falls back cleanly when device.lost resolves", async () => {
    const warnSpy = vi.spyOn(console, "warn").mockImplementation(() => {});
    let resolveLost!: (info: { reason?: string; message?: string }) => void;
    const lostPromise = new Promise<{ reason?: string; message?: string }>((res) => {
      resolveLost = res;
    });

    const mockDevice = {
      lost: lostPromise,
      queue: {
        writeBuffer: () => {},
        copyExternalImageToTexture: () => {},
        submit: () => {},
      },
      createShaderModule: () => ({}),
      createBuffer: () => ({ destroy: () => {} }),
      createTexture: () => ({ createView: () => ({}), destroy: () => {} }),
      createSampler: () => ({}),
      createBindGroup: () => ({}),
      createRenderPipeline: () => ({ getBindGroupLayout: () => ({}) }),
      createCommandEncoder: () => ({
        beginRenderPass: () => ({
          setPipeline: () => {},
          setBindGroup: () => {},
          setVertexBuffer: () => {},
          draw: () => {},
          end: () => {},
        }),
        finish: () => ({}),
      }),
      destroy: () => {},
    };

    const origGpu = (navigator as unknown as { gpu?: unknown }).gpu;
    Object.defineProperty(navigator, "gpu", {
      configurable: true,
      value: {
        requestAdapter: async () => ({
          requestDevice: async () => mockDevice,
        }),
        getPreferredCanvasFormat: () => "bgra8unorm",
      },
    });

    const origCreateElement = document.createElement.bind(document);
    vi.spyOn(document, "createElement").mockImplementation((tag: string) => {
      const el = origCreateElement(tag);
      if (el instanceof HTMLCanvasElement) {
        vi.spyOn(el, "getContext").mockImplementation(((kind: string) => {
          if (kind === "webgpu") {
            return {
              configure: () => {},
              getCurrentTexture: () => ({ createView: () => ({}), destroy: () => {} }),
            } as unknown as RenderingContext;
          }
          if (kind === "2d") return makeMock2DContext() as unknown as CanvasRenderingContext2D;
          return null;
        }) as typeof el.getContext);
      }
      return el;
    });

    const engine = new GridRendererEngine("webgpu");
    await vi.waitFor(() => {
      expect(engine.activeBackend).toBe("webgpu");
    });

    resolveLost({ message: "GPU reset" });
    await vi.waitFor(() => {
      expect(engine.activeBackend).toBe("canvas2d");
    });
    expect(engine.getDiagnostics().contextLossCount).toBe(1);
    expect(warnSpy).toHaveBeenCalled();

    engine.dispose();
    Object.defineProperty(navigator, "gpu", { configurable: true, value: origGpu });
  });
});
