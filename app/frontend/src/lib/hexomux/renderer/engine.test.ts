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
import { detectSoftwareWebGLRenderer } from "./webgl2-backend";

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
    let lost = false;
    let glCanvasEl: HTMLCanvasElement | null = null;
    const loseExt = {
      loseContext: () => {
        lost = true;
        glCanvasEl?.dispatchEvent(new Event("webglcontextlost", { cancelable: true }));
      },
      restoreContext: () => {
        lost = false;
        glCanvasEl?.dispatchEvent(new Event("webglcontextrestored"));
      },
    };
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
      isContextLost: () => lost,
      // Mirror WebGL spec: getExtension returns null once context is lost.
      getExtension: (name: string) =>
        !lost && name === "WEBGL_lose_context" ? loseExt : null,
      createShader: () => (lost ? null : {}),
      shaderSource: () => {},
      compileShader: () => {},
      getShaderParameter: () => !lost,
      deleteShader: () => {},
      createProgram: () => (lost ? null : {}),
      attachShader: () => {},
      linkProgram: () => {},
      getProgramParameter: () => !lost,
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
        vi.spyOn(el, "getContext").mockImplementation(((kind: string) => {
          if (kind === "webgl2") {
            glCanvasEl = el;
            return mockGl as unknown as WebGL2RenderingContext;
          }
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

    // Simulate restore via cached WEBGL_lose_context -> resumes WebGL2 with no second loss
    engine.simulateContextRestored();
    expect(engine.activeBackend).toBe("webgl2");
    expect(engine.getDiagnostics().contextLossCount).toBe(1);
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
        // Enforce real browser canvas single-context-mode lock-in so any
        // attempt to call getContext("webgpu") on a "2d"-locked display
        // canvas (or vice versa) returns null just like Chromium does.
        let lockedMode: string | null = null;
        vi.spyOn(el, "getContext").mockImplementation(((kind: string) => {
          if (lockedMode !== null && lockedMode !== kind) return null;
          if (kind === "webgpu") {
            lockedMode = "webgpu";
            return {
              configure: () => {},
              getCurrentTexture: () => ({ createView: () => ({}), destroy: () => {} }),
            } as unknown as RenderingContext;
          }
          if (kind === "2d") {
            lockedMode = "2d";
            return makeMock2DContext() as unknown as CanvasRenderingContext2D;
          }
          return null;
        }) as typeof el.getContext);
      }
      return el;
    });

    const { canvas: displayCanvas, ctx: displayCtx } = makeCanvasWith2D();
    const palette = new ResolvedPalette(DEFAULT_DARK_THEME.palette);

    // Start in auto (Canvas2D synchronously, then promote to WebGPU) onto a
    // single 2D-locked display canvas.
    const engine = new GridRendererEngine("auto");
    engine.registerPane("p1", () => ({
      canvas: displayCanvas,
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
    expect(engine.activeBackend).toBe("canvas2d");

    await vi.waitFor(() => {
      expect(engine.activeBackend).toBe("webgpu");
    });

    displayCtx.calls.length = 0;
    engine.requestRender("p1");
    engine.flushDirtyPanes();
    expect(displayCtx.calls.some((c) => c.op === "drawImage")).toBe(true);

    resolveLost({ message: "GPU reset" });
    await vi.waitFor(() => {
      expect(engine.activeBackend).toBe("canvas2d");
    });
    expect(engine.getDiagnostics().contextLossCount).toBe(1);
    expect(warnSpy).toHaveBeenCalled();

    // Verify fallback still renders onto the same 2D display canvas
    displayCtx.calls.length = 0;
    engine.requestRender("p1");
    engine.flushDirtyPanes();
    expect(displayCtx.calls.some((c) => c.op === "fillText")).toBe(true);

    engine.dispose();
    Object.defineProperty(navigator, "gpu", { configurable: true, value: origGpu });
  });

  it("rebuilds instances once if GlyphAtlas grows mid-frame", () => {
    const atlas = new GlyphAtlas({ fontSizeCss: 48, dpr: 2 });
    const palette = new ResolvedPalette(DEFAULT_DARK_THEME.palette);
    const builder = new PaneInstanceBuilder();

    // Fill atlas almost to 1024x1024 capacity so a single frame crosses the threshold
    for (let i = 0; i < 160; i++) {
      atlas.getOrRasterize(String.fromCodePoint(0x4e00 + i), false, false, CellWidth.Wide);
    }
    const genBefore = atlas.atlasGeneration;

    const cells: GridCell[] = [];
    for (let i = 0; i < 40; i++) {
      cells.push({
        contentKind: CellContentKind.Rune,
        charCode: 0x5000 + i,
        grapheme: "",
        width: CellWidth.Wide,
        style: DEFAULT_CELL_STYLE,
      });
    }
    const frame: PaneRenderFrame = {
      canvas: document.createElement("canvas"),
      cols: cells.length,
      rows: 1,
      modes: 0,
      cursor: { col: 0, row: 0, visible: false, shape: "block", blinking: false },
      cursorVisibleNow: false,
      focused: true,
      blinkVisible: true,
      rowsData: [{ flags: RowFlag.None, cells }],
      palette,
      hoveredHyperlinkId: 0,
    };

    builder.build(frame, atlas);
    expect(atlas.atlasGeneration).toBeGreaterThan(genBefore);
    // All 40 glyphs must carry the post-growth UVs matching the current atlas size
    const firstGlyphWidthPx = builder.glyphs.data[2];
    const firstU1MinusU0 = builder.glyphs.data[6] - builder.glyphs.data[4];
    expect(firstU1MinusU0).toBeCloseTo(firstGlyphWidthPx / atlas.width, 5);
  });

  it("detects software WebGL2 rasterizers and skips them under 'auto' while honoring explicit 'webgl2'", () => {
    const loseContextSpy = vi.fn();
    const makeGlMock = (rendererStr: string, vendorStr = "Google Inc.") => ({
      RENDERER: 0x1f01,
      VENDOR: 0x1f00,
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
      getExtension: (name: string) => {
        if (name === "WEBGL_debug_renderer_info") {
          return { UNMASKED_RENDERER_WEBGL: 0x9246, UNMASKED_VENDOR_WEBGL: 0x9245 };
        }
        if (name === "WEBGL_lose_context") {
          return { loseContext: loseContextSpy };
        }
        return null;
      },
      getParameter: (param: number) => {
        if (param === 0x9246 || param === 0x1f01) return rendererStr;
        if (param === 0x9245 || param === 0x1f00) return vendorStr;
        return "";
      },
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
    });

    for (const sw of [
      "ANGLE (Google, Vulkan 1.3.0 (SwiftShader Device (Subzero)), SwiftShader driver)",
      "llvmpipe (LLVM 15.0.7, 256 bits)",
      "softpipe",
      "Microsoft Basic Render Driver",
      "Mesa OffScreen",
    ]) {
      expect(
        detectSoftwareWebGLRenderer(makeGlMock(sw) as unknown as WebGL2RenderingContext).isSoftware,
        sw,
      ).toBe(true);
    }
    expect(
      detectSoftwareWebGLRenderer(
        makeGlMock("ANGLE (NVIDIA, NVIDIA GeForce RTX 4090)") as unknown as WebGL2RenderingContext,
      ).isSoftware,
    ).toBe(false);

    // Under "auto" on SwiftShader -> selects canvas2d with webglContextCount === 0
    // and explicitly releases/zeros the rejected software-GL probe context.
    let activeRenderer = "ANGLE (Google, SwiftShader Device)";
    const createdWebGLCanvases: HTMLCanvasElement[] = [];
    const origCreateElement = document.createElement.bind(document);
    vi.spyOn(document, "createElement").mockImplementation((tag: string) => {
      const el = origCreateElement(tag);
      if (el instanceof HTMLCanvasElement) {
        vi.spyOn(el, "getContext").mockImplementation(((kind: string) => {
          if (kind === "webgl2") {
            createdWebGLCanvases.push(el);
            return makeGlMock(activeRenderer) as unknown as WebGL2RenderingContext;
          }
          if (kind === "2d") return makeMock2DContext() as unknown as CanvasRenderingContext2D;
          return null;
        }) as typeof el.getContext);
      }
      return el;
    });

    const autoSwEngine = new GridRendererEngine("auto");
    expect(autoSwEngine.activeBackend).toBe("canvas2d");
    expect(autoSwEngine.getDiagnostics().webglContextCount).toBe(0);
    expect(loseContextSpy).toHaveBeenCalledTimes(1);
    expect(createdWebGLCanvases).toHaveLength(1);
    expect(createdWebGLCanvases[0].width).toBe(0);
    expect(createdWebGLCanvases[0].height).toBe(0);

    // Explicit "webgl2" override honors WebGL2 even on software GL
    autoSwEngine.setPreferredBackend("webgl2");
    expect(autoSwEngine.activeBackend).toBe("webgl2");
    expect(autoSwEngine.getDiagnostics().webglContextCount).toBe(1);
    autoSwEngine.dispose();

    // Under "auto" on hardware GPU -> selects webgl2
    activeRenderer = "ANGLE (Apple, Apple M3 Max, OpenGL 4.1)";
    const autoHwEngine = new GridRendererEngine("auto");
    expect(autoHwEngine.activeBackend).toBe("webgl2");
    expect(autoHwEngine.getDiagnostics().webglContextCount).toBe(1);
    autoHwEngine.dispose();
  });

  it("skips WebGPU fallback adapters under 'auto' while honoring explicit 'webgpu'", async () => {
    const mockDevice = {
      lost: new Promise<{ reason?: string; message?: string }>(() => {}),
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
          isFallbackAdapter: true,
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

    const engine = new GridRendererEngine("auto");
    await new Promise((r) => setTimeout(r, 20));
    expect(engine.activeBackend).toBe("canvas2d");

    engine.setPreferredBackend("webgpu");
    await vi.waitFor(() => {
      expect(engine.activeBackend).toBe("webgpu");
    });

    engine.dispose();
    Object.defineProperty(navigator, "gpu", { configurable: true, value: origGpu });
  });
});
