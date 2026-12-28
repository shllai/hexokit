import {
  GLYPH_FLOATS_PER_INSTANCE,
  PaneInstanceBuilder,
  SOLID_FLOATS_PER_INSTANCE,
} from "./gpu-instances";
import type { GlyphAtlas } from "./glyph-atlas";
import type { PaneRenderFrame, RendererBackend } from "./types-renderer";

const SOLID_VS = `#version 300 es
precision highp float;
layout(location = 0) in vec2 a_unit;
layout(location = 1) in vec4 a_rect;
layout(location = 2) in vec4 a_color;
layout(location = 3) in float a_kind;
uniform vec2 u_viewport;
out vec4 v_color;
out float v_kind;
out vec2 v_local;
out vec2 v_size;
void main() {
  vec2 px = a_rect.xy + a_unit * a_rect.zw;
  vec2 ndc = vec2((px.x / u_viewport.x) * 2.0 - 1.0, 1.0 - (px.y / u_viewport.y) * 2.0);
  gl_Position = vec4(ndc, 0.0, 1.0);
  v_color = a_color;
  v_kind = a_kind;
  v_local = a_unit * a_rect.zw;
  v_size = a_rect.zw;
}`;

const SOLID_FS = `#version 300 es
precision highp float;
in vec4 v_color;
in float v_kind;
in vec2 v_local;
in vec2 v_size;
out vec4 outColor;
void main() {
  if (v_kind > 0.5 && v_kind < 1.5) {
    float wave = 0.5 + 0.35 * sin(v_local.x * 1.15);
    float dist = abs((v_local.y / max(v_size.y, 1.0)) - wave);
    if (dist > 0.25) discard;
  } else if (v_kind > 1.5 && v_kind < 2.5) {
    if (mod(floor(v_local.x / 2.0), 2.0) >= 1.0) discard;
  } else if (v_kind > 2.5) {
    if (mod(floor(v_local.x / 4.0), 2.0) >= 1.0) discard;
  }
  outColor = v_color;
}`;

const GLYPH_VS = `#version 300 es
precision highp float;
layout(location = 0) in vec2 a_unit;
layout(location = 1) in vec4 a_rect;
layout(location = 2) in vec4 a_uv;
layout(location = 3) in vec4 a_color;
layout(location = 4) in float a_isColor;
uniform vec2 u_viewport;
out vec2 v_uv;
out vec4 v_color;
out float v_isColor;
void main() {
  vec2 px = a_rect.xy + a_unit * a_rect.zw;
  vec2 ndc = vec2((px.x / u_viewport.x) * 2.0 - 1.0, 1.0 - (px.y / u_viewport.y) * 2.0);
  gl_Position = vec4(ndc, 0.0, 1.0);
  v_uv = mix(a_uv.xy, a_uv.zw, a_unit);
  v_color = a_color;
  v_isColor = a_isColor;
}`;

const GLYPH_FS = `#version 300 es
precision highp float;
uniform sampler2D u_atlas;
in vec2 v_uv;
in vec4 v_color;
in float v_isColor;
out vec4 outColor;
void main() {
  vec4 texel = texture(u_atlas, v_uv);
  if (v_isColor > 0.5) {
    outColor = vec4(texel.rgb, texel.a * v_color.a);
  } else {
    outColor = vec4(v_color.rgb, texel.a * v_color.a);
  }
}`;

const QUAD_VERTS = new Float32Array([
  0, 0,
  1, 0,
  0, 1,
  0, 1,
  1, 0,
  1, 1,
]);

export interface WebGL2Callbacks {
  onContextLost: () => void;
  onContextRestored: () => void;
}

export interface WebGL2CreateOptions {
  allowSoftware?: boolean;
}

export interface WebGLRendererInfo {
  isSoftware: boolean;
  renderer: string;
  vendor: string;
}

const SOFTWARE_GL_RE =
  /\b(swiftshader|llvmpipe|softpipe|software|basic render driver|mesa offscreen|microsoft basic render)\b/i;

/**
 * Inspect WEBGL_debug_renderer_info and standard GL_RENDERER/GL_VENDOR strings
 * to detect CPU software WebGL2 rasterizers (e.g. SwiftShader, llvmpipe,
 * Microsoft Basic Render Driver) where offscreen WebGL2 -> 2D drawImage blits
 * trigger synchronous GPU readback stalls.
 */
export function detectSoftwareWebGLRenderer(gl: WebGL2RenderingContext): WebGLRendererInfo {
  let unmaskedRenderer = "";
  let unmaskedVendor = "";
  let glRenderer = "";
  let glVendor = "";

  try {
    const dbg = gl.getExtension("WEBGL_debug_renderer_info");
    if (dbg) {
      const r = gl.getParameter(dbg.UNMASKED_RENDERER_WEBGL);
      const v = gl.getParameter(dbg.UNMASKED_VENDOR_WEBGL);
      if (typeof r === "string") unmaskedRenderer = r;
      if (typeof v === "string") unmaskedVendor = v;
    }
  } catch {
    // Ignore debug extension failures
  }

  try {
    const r = gl.getParameter(gl.RENDERER);
    if (typeof r === "string") glRenderer = r;
  } catch {
    // Ignore
  }
  try {
    const v = gl.getParameter(gl.VENDOR);
    if (typeof v === "string") glVendor = v;
  } catch {
    // Ignore
  }

  const renderer = unmaskedRenderer || glRenderer;
  const vendor = unmaskedVendor || glVendor;
  const isSoftware = [unmaskedRenderer, unmaskedVendor, glRenderer, glVendor].some((s) =>
    SOFTWARE_GL_RE.test(s),
  );
  return { isSoftware, renderer, vendor };
}

function compileShader(gl: WebGL2RenderingContext, type: number, src: string): WebGLShader {
  const shader = gl.createShader(type);
  if (!shader) throw new Error("failed to create WebGL2 shader");
  gl.shaderSource(shader, src);
  gl.compileShader(shader);
  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
    const info = gl.getShaderInfoLog(shader) || "unknown error";
    gl.deleteShader(shader);
    throw new Error(`WebGL2 shader compile failed: ${info}`);
  }
  return shader;
}

function createProgram(gl: WebGL2RenderingContext, vsSrc: string, fsSrc: string): WebGLProgram {
  const vs = compileShader(gl, gl.VERTEX_SHADER, vsSrc);
  const fs = compileShader(gl, gl.FRAGMENT_SHADER, fsSrc);
  const prog = gl.createProgram();
  if (!prog) throw new Error("failed to create WebGL2 program");
  gl.attachShader(prog, vs);
  gl.attachShader(prog, fs);
  gl.linkProgram(prog);
  gl.deleteShader(vs);
  gl.deleteShader(fs);
  if (!gl.getProgramParameter(prog, gl.LINK_STATUS)) {
    const info = gl.getProgramInfoLog(prog) || "unknown link error";
    gl.deleteProgram(prog);
    throw new Error(`WebGL2 program link failed: ${info}`);
  }
  return prog;
}

/**
 * Single shared offscreen WebGL2 renderer across all mounted panes in a tab.
 * Uses 1 WebGL2RenderingContext total and blits rendered pane frames onto each
 * pane's 2D display canvas, avoiding Chromium's ~16-context eviction limit.
 */
export class WebGL2Backend implements RendererBackend {
  readonly kind = "webgl2" as const;
  readonly isSoftwareRenderer: boolean;
  readonly rendererInfo: WebGLRendererInfo;

  private readonly canvas: HTMLCanvasElement;
  private gl: WebGL2RenderingContext | null = null;
  private contextLost = false;
  private readonly callbacks: WebGL2Callbacks;

  private quadVbo: WebGLBuffer | null = null;
  private solidProg: WebGLProgram | null = null;
  private solidVao: WebGLVertexArrayObject | null = null;
  private solidVbo: WebGLBuffer | null = null;
  private solidViewportLoc: WebGLUniformLocation | null = null;

  private glyphProg: WebGLProgram | null = null;
  private glyphVao: WebGLVertexArrayObject | null = null;
  private glyphVbo: WebGLBuffer | null = null;
  private glyphViewportLoc: WebGLUniformLocation | null = null;
  private glyphAtlasLoc: WebGLUniformLocation | null = null;
  private atlasTex: WebGLTexture | null = null;

  private syncedAtlasGen = -1;
  private syncedDirtyVer = -1;
  private loseContextExt: WEBGL_lose_context | null = null;
  private readonly builder = new PaneInstanceBuilder();

  private readonly onLost = (e: Event) => {
    e.preventDefault();
    this.contextLost = true;
    this.callbacks.onContextLost();
  };

  private readonly onRestored = () => {
    this.contextLost = false;
    this.syncedAtlasGen = -1;
    this.syncedDirtyVer = -1;
    try {
      this.initGLResources();
      this.callbacks.onContextRestored();
    } catch {
      this.contextLost = true;
      this.callbacks.onContextLost();
    }
  };

  private constructor(
    canvas: HTMLCanvasElement,
    gl: WebGL2RenderingContext,
    callbacks: WebGL2Callbacks,
    rendererInfo: WebGLRendererInfo,
  ) {
    this.canvas = canvas;
    this.gl = gl;
    this.callbacks = callbacks;
    this.rendererInfo = rendererInfo;
    this.isSoftwareRenderer = rendererInfo.isSoftware;
    this.canvas.addEventListener("webglcontextlost", this.onLost);
    this.canvas.addEventListener("webglcontextrestored", this.onRestored);
    this.initGLResources();
  }

  static create(callbacks: WebGL2Callbacks, opts?: WebGL2CreateOptions): WebGL2Backend | null {
    if (typeof document === "undefined") return null;
    const canvas = document.createElement("canvas");
    canvas.width = 512;
    canvas.height = 512;
    let gl: WebGL2RenderingContext | null = null;
    try {
      gl = canvas.getContext("webgl2", {
        alpha: false,
        antialias: false,
        depth: false,
        stencil: false,
        preserveDrawingBuffer: true,
      });
    } catch {
      gl = null;
    }
    if (!gl) return null;
    const rendererInfo = detectSoftwareWebGLRenderer(gl);
    if (!opts?.allowSoftware && rendererInfo.isSoftware) {
      gl.getExtension("WEBGL_lose_context")?.loseContext();
      canvas.width = 0;
      canvas.height = 0;
      return null;
    }
    try {
      return new WebGL2Backend(canvas, gl, callbacks, rendererInfo);
    } catch {
      gl.getExtension("WEBGL_lose_context")?.loseContext();
      canvas.width = 0;
      canvas.height = 0;
      return null;
    }
  }

  get isContextLost(): boolean {
    return this.contextLost || (this.gl ? this.gl.isContextLost() : true);
  }

  simulateLoss(): void {
    const ext = this.loseContextExt ?? this.gl?.getExtension("WEBGL_lose_context") ?? null;
    if (ext) {
      this.loseContextExt = ext;
      ext.loseContext();
    } else {
      this.canvas.dispatchEvent(new Event("webglcontextlost", { cancelable: true }));
    }
  }

  simulateRestore(): void {
    if (this.loseContextExt) {
      this.loseContextExt.restoreContext();
    } else {
      this.canvas.dispatchEvent(new Event("webglcontextrestored"));
    }
  }

  renderPane(frame: PaneRenderFrame, atlas: GlyphAtlas): boolean {
    const gl = this.gl;
    if (!gl || this.isContextLost) return false;

    const targetCtx = frame.canvas.getContext("2d");
    if (!targetCtx) return false;

    const { width, height } = this.builder.build(frame, atlas);
    if (frame.canvas.width !== width || frame.canvas.height !== height) {
      frame.canvas.width = width;
      frame.canvas.height = height;
    }

    if (this.canvas.width < width || this.canvas.height < height) {
      this.canvas.width = Math.max(this.canvas.width, width);
      this.canvas.height = Math.max(this.canvas.height, height);
    }

    this.syncAtlasTexture(gl, atlas);

    const vpY = this.canvas.height - height;
    gl.viewport(0, vpY, width, height);
    gl.enable(gl.SCISSOR_TEST);
    gl.scissor(0, vpY, width, height);

    const bg = frame.palette.background;
    gl.clearColor(bg.r / 255, bg.g / 255, bg.b / 255, 1);
    gl.clear(gl.COLOR_BUFFER_BIT);

    gl.enable(gl.BLEND);
    gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);

    const solidCount = this.builder.solidInstanceCount;
    if (solidCount > 0 && this.solidProg && this.solidVao && this.solidVbo) {
      gl.useProgram(this.solidProg);
      gl.uniform2f(this.solidViewportLoc, width, height);
      gl.bindVertexArray(this.solidVao);
      gl.bindBuffer(gl.ARRAY_BUFFER, this.solidVbo);
      gl.bufferData(
        gl.ARRAY_BUFFER,
        this.builder.solids.data.subarray(0, this.builder.solids.count),
        gl.DYNAMIC_DRAW,
      );
      gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, solidCount);
    }

    const glyphCount = this.builder.glyphInstanceCount;
    if (glyphCount > 0 && this.glyphProg && this.glyphVao && this.glyphVbo && this.atlasTex) {
      gl.useProgram(this.glyphProg);
      gl.uniform2f(this.glyphViewportLoc, width, height);
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, this.atlasTex);
      gl.uniform1i(this.glyphAtlasLoc, 0);
      gl.bindVertexArray(this.glyphVao);
      gl.bindBuffer(gl.ARRAY_BUFFER, this.glyphVbo);
      gl.bufferData(
        gl.ARRAY_BUFFER,
        this.builder.glyphs.data.subarray(0, this.builder.glyphs.count),
        gl.DYNAMIC_DRAW,
      );
      gl.drawArraysInstanced(gl.TRIANGLES, 0, 6, glyphCount);
    }

    gl.bindVertexArray(null);
    gl.disable(gl.SCISSOR_TEST);

    targetCtx.drawImage(this.canvas, 0, 0, width, height, 0, 0, width, height);
    return true;
  }

  dispose(): void {
    this.canvas.removeEventListener("webglcontextlost", this.onLost);
    this.canvas.removeEventListener("webglcontextrestored", this.onRestored);
    const gl = this.gl;
    if (gl) {
      if (this.quadVbo) gl.deleteBuffer(this.quadVbo);
      if (this.solidVbo) gl.deleteBuffer(this.solidVbo);
      if (this.solidVao) gl.deleteVertexArray(this.solidVao);
      if (this.solidProg) gl.deleteProgram(this.solidProg);
      if (this.glyphVbo) gl.deleteBuffer(this.glyphVbo);
      if (this.glyphVao) gl.deleteVertexArray(this.glyphVao);
      if (this.glyphProg) gl.deleteProgram(this.glyphProg);
      if (this.atlasTex) gl.deleteTexture(this.atlasTex);
      (this.loseContextExt ?? gl.getExtension("WEBGL_lose_context"))?.loseContext();
    }
    this.canvas.width = 0;
    this.canvas.height = 0;
    this.gl = null;
    this.loseContextExt = null;
  }

  private initGLResources(): void {
    const gl = this.gl;
    if (!gl) return;
    if (!this.loseContextExt) {
      this.loseContextExt = gl.getExtension("WEBGL_lose_context");
    }

    this.quadVbo = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, this.quadVbo);
    gl.bufferData(gl.ARRAY_BUFFER, QUAD_VERTS, gl.STATIC_DRAW);

    // Solid shader + VAO
    this.solidProg = createProgram(gl, SOLID_VS, SOLID_FS);
    this.solidViewportLoc = gl.getUniformLocation(this.solidProg, "u_viewport");
    this.solidVao = gl.createVertexArray();
    this.solidVbo = gl.createBuffer();
    gl.bindVertexArray(this.solidVao);
    gl.bindBuffer(gl.ARRAY_BUFFER, this.quadVbo);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);

    const solidStride = SOLID_FLOATS_PER_INSTANCE * 4;
    gl.bindBuffer(gl.ARRAY_BUFFER, this.solidVbo);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 4, gl.FLOAT, false, solidStride, 0);
    gl.vertexAttribDivisor(1, 1);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, solidStride, 16);
    gl.vertexAttribDivisor(2, 1);
    gl.enableVertexAttribArray(3);
    gl.vertexAttribPointer(3, 1, gl.FLOAT, false, solidStride, 32);
    gl.vertexAttribDivisor(3, 1);

    // Glyph shader + VAO
    this.glyphProg = createProgram(gl, GLYPH_VS, GLYPH_FS);
    this.glyphViewportLoc = gl.getUniformLocation(this.glyphProg, "u_viewport");
    this.glyphAtlasLoc = gl.getUniformLocation(this.glyphProg, "u_atlas");
    this.glyphVao = gl.createVertexArray();
    this.glyphVbo = gl.createBuffer();
    gl.bindVertexArray(this.glyphVao);
    gl.bindBuffer(gl.ARRAY_BUFFER, this.quadVbo);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);

    const glyphStride = GLYPH_FLOATS_PER_INSTANCE * 4;
    gl.bindBuffer(gl.ARRAY_BUFFER, this.glyphVbo);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 4, gl.FLOAT, false, glyphStride, 0);
    gl.vertexAttribDivisor(1, 1);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, glyphStride, 16);
    gl.vertexAttribDivisor(2, 1);
    gl.enableVertexAttribArray(3);
    gl.vertexAttribPointer(3, 4, gl.FLOAT, false, glyphStride, 32);
    gl.vertexAttribDivisor(3, 1);
    gl.enableVertexAttribArray(4);
    gl.vertexAttribPointer(4, 1, gl.FLOAT, false, glyphStride, 48);
    gl.vertexAttribDivisor(4, 1);

    this.atlasTex = gl.createTexture();
    gl.bindTexture(gl.TEXTURE_2D, this.atlasTex);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    gl.bindVertexArray(null);
  }

  private syncAtlasTexture(gl: WebGL2RenderingContext, atlas: GlyphAtlas): void {
    if (
      this.syncedAtlasGen === atlas.atlasGeneration &&
      this.syncedDirtyVer === atlas.dirtyVersion
    ) {
      return;
    }
    const src = atlas.getSourceCanvas();
    if (!src || !this.atlasTex) return;
    gl.bindTexture(gl.TEXTURE_2D, this.atlasTex);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, src);
    this.syncedAtlasGen = atlas.atlasGeneration;
    this.syncedDirtyVer = atlas.dirtyVersion;
  }
}
