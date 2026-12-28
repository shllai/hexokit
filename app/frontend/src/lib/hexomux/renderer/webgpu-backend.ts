import {
  GLYPH_FLOATS_PER_INSTANCE,
  PaneInstanceBuilder,
  SOLID_FLOATS_PER_INSTANCE,
} from "./gpu-instances";
import type { GlyphAtlas } from "./glyph-atlas";
import type { PaneRenderFrame, RendererBackend } from "./types-renderer";

// Minimal structural WebGPU interfaces so TypeScript compiles cleanly without
// requiring @webgpu/types as a dependency.
interface GpuLikeNavigator {
  gpu?: {
    requestAdapter(): Promise<GpuLikeAdapter | null>;
    getPreferredCanvasFormat(): string;
  };
}

interface GpuLikeAdapter {
  isFallbackAdapter?: boolean;
  info?: { isFallbackAdapter?: boolean };
  requestDevice(): Promise<GpuLikeDevice>;
}

export interface WebGPUCreateOptions {
  allowFallback?: boolean;
}

interface GpuLikeDevice {
  lost: Promise<{ reason?: string; message?: string }>;
  queue: {
    writeBuffer(buffer: GpuLikeBuffer, offset: number, data: ArrayBufferView): void;
    copyExternalImageToTexture(
      source: { source: HTMLCanvasElement },
      destination: { texture: GpuLikeTexture },
      copySize: [number, number],
    ): void;
    submit(commands: unknown[]): void;
  };
  createShaderModule(desc: { code: string }): unknown;
  createBuffer(desc: { size: number; usage: number }): GpuLikeBuffer;
  createTexture(desc: {
    size: [number, number];
    format: string;
    usage: number;
  }): GpuLikeTexture;
  createSampler(desc: { magFilter: string; minFilter: string }): unknown;
  createBindGroup(desc: {
    layout: unknown;
    entries: Array<{ binding: number; resource: unknown }>;
  }): unknown;
  createRenderPipeline(desc: unknown): GpuLikePipeline;
  createCommandEncoder(): GpuLikeCommandEncoder;
  destroy?(): void;
}

interface GpuLikeBuffer {
  destroy(): void;
}

interface GpuLikeTexture {
  createView(): unknown;
  destroy(): void;
}

interface GpuLikePipeline {
  getBindGroupLayout(index: number): unknown;
}

interface GpuLikeCommandEncoder {
  beginRenderPass(desc: unknown): {
    setPipeline(p: GpuLikePipeline): void;
    setBindGroup(index: number, bg: unknown): void;
    setVertexBuffer(slot: number, buf: GpuLikeBuffer): void;
    draw(vertexCount: number, instanceCount?: number): void;
    end(): void;
  };
  finish(): unknown;
}

interface GpuLikeCanvasContext {
  configure(desc: { device: GpuLikeDevice; format: string; alphaMode?: string }): void;
  getCurrentTexture(): GpuLikeTexture;
}

const WGSL_SOLID = `
struct Uniforms { viewport: vec2f };
@group(0) @binding(0) var<uniform> u: Uniforms;
struct VsOut {
  @builtin(position) pos: vec4f,
  @location(0) color: vec4f,
  @location(1) kind: f32,
  @location(2) local: vec2f,
  @location(3) size: vec2f,
};
@vertex fn vs(
  @location(0) unit: vec2f,
  @location(1) rect: vec4f,
  @location(2) color: vec4f,
  @location(3) kind: f32,
) -> VsOut {
  var out: VsOut;
  let px = rect.xy + unit * rect.zw;
  let ndc = vec2f((px.x / u.viewport.x) * 2.0 - 1.0, 1.0 - (px.y / u.viewport.y) * 2.0);
  out.pos = vec4f(ndc, 0.0, 1.0);
  out.color = color;
  out.kind = kind;
  out.local = unit * rect.zw;
  out.size = rect.zw;
  return out;
}
@fragment fn fs(in: VsOut) -> @location(0) vec4f {
  if (in.kind > 0.5 && in.kind < 1.5) {
    let wave = 0.5 + 0.35 * sin(in.local.x * 1.15);
    if (abs((in.local.y / max(in.size.y, 1.0)) - wave) > 0.25) { discard; }
  } else if (in.kind > 1.5 && in.kind < 2.5) {
    if ((u32(floor(in.local.x / 2.0)) % 2u) == 1u) { discard; }
  } else if (in.kind > 2.5) {
    if ((u32(floor(in.local.x / 4.0)) % 2u) == 1u) { discard; }
  }
  return in.color;
}
`;

const WGSL_GLYPH = `
struct Uniforms { viewport: vec2f };
@group(0) @binding(0) var<uniform> u: Uniforms;
@group(0) @binding(1) var atlasTex: texture_2d<f32>;
@group(0) @binding(2) var atlasSamp: sampler;
struct VsOut {
  @builtin(position) pos: vec4f,
  @location(0) uv: vec2f,
  @location(1) color: vec4f,
  @location(2) isColor: f32,
};
@vertex fn vs(
  @location(0) unit: vec2f,
  @location(1) rect: vec4f,
  @location(2) uv: vec4f,
  @location(3) color: vec4f,
  @location(4) isColor: f32,
) -> VsOut {
  var out: VsOut;
  let px = rect.xy + unit * rect.zw;
  let ndc = vec2f((px.x / u.viewport.x) * 2.0 - 1.0, 1.0 - (px.y / u.viewport.y) * 2.0);
  out.pos = vec4f(ndc, 0.0, 1.0);
  out.uv = mix(uv.xy, uv.zw, unit);
  out.color = color;
  out.isColor = isColor;
  return out;
}
@fragment fn fs(in: VsOut) -> @location(0) vec4f {
  let texel = textureSample(atlasTex, atlasSamp, in.uv);
  if (in.isColor > 0.5) {
    return vec4f(texel.rgb, texel.a * in.color.a);
  }
  return vec4f(in.color.rgb, texel.a * in.color.a);
}
`;

const GPU_BUFFER_USAGE_VERTEX = 0x0020;
const GPU_BUFFER_USAGE_UNIFORM = 0x0040;
const GPU_BUFFER_USAGE_COPY_DST = 0x0008;
const GPU_TEX_USAGE_SAMPLED = 0x0004;
const GPU_TEX_USAGE_COPY_DST = 0x0002;
const GPU_TEX_USAGE_RENDER_ATTACHMENT = 0x0010;

const QUAD_VERTS = new Float32Array([0, 0, 1, 0, 0, 1, 0, 1, 1, 0, 1, 1]);

/**
 * Single shared offscreen WebGPU renderer across all mounted panes in a tab.
 * Renders onto one offscreen WebGPU canvas and blits onto each pane's 2D
 * display canvas so pane canvases stay strictly "2d" across WebGPU/WebGL2/Canvas2D
 * promotion and fallback transitions without context-mode lock-in.
 */
export class WebGPUBackend implements RendererBackend {
  readonly kind = "webgpu" as const;
  readonly isFallbackAdapter: boolean;

  private readonly canvas: HTMLCanvasElement;
  private readonly ctx: GpuLikeCanvasContext;
  private readonly device: GpuLikeDevice;
  private readonly format: string;
  private readonly quadBuf: GpuLikeBuffer;
  private readonly uniformBuf: GpuLikeBuffer;
  private readonly solidPipeline: GpuLikePipeline;
  private readonly glyphPipeline: GpuLikePipeline;
  private readonly solidBindGroup: unknown;
  private readonly sampler: unknown;

  private solidInstanceBuf: GpuLikeBuffer;
  private solidInstanceCap = 4096 * SOLID_FLOATS_PER_INSTANCE * 4;
  private glyphInstanceBuf: GpuLikeBuffer;
  private glyphInstanceCap = 4096 * GLYPH_FLOATS_PER_INSTANCE * 4;

  private atlasTex: GpuLikeTexture | null = null;
  private atlasTexW = 0;
  private atlasTexH = 0;
  private glyphBindGroup: unknown = null;
  private syncedAtlasGen = -1;
  private syncedDirtyVer = -1;
  private lost = false;

  private readonly builder = new PaneInstanceBuilder();

  private constructor(
    canvas: HTMLCanvasElement,
    ctx: GpuLikeCanvasContext,
    device: GpuLikeDevice,
    format: string,
    isFallbackAdapter: boolean,
    onLost: (reason: string) => void,
  ) {
    this.canvas = canvas;
    this.ctx = ctx;
    this.device = device;
    this.format = format;
    this.isFallbackAdapter = isFallbackAdapter;

    this.ctx.configure({
      device: this.device,
      format: this.format,
      alphaMode: "opaque",
    });

    void device.lost.then((info) => {
      this.lost = true;
      onLost(info?.message ?? info?.reason ?? "webgpu device lost");
    });

    this.quadBuf = device.createBuffer({
      size: QUAD_VERTS.byteLength,
      usage: GPU_BUFFER_USAGE_VERTEX | GPU_BUFFER_USAGE_COPY_DST,
    });
    device.queue.writeBuffer(this.quadBuf, 0, QUAD_VERTS);

    this.uniformBuf = device.createBuffer({
      size: 16,
      usage: GPU_BUFFER_USAGE_UNIFORM | GPU_BUFFER_USAGE_COPY_DST,
    });

    this.solidInstanceBuf = device.createBuffer({
      size: this.solidInstanceCap,
      usage: GPU_BUFFER_USAGE_VERTEX | GPU_BUFFER_USAGE_COPY_DST,
    });
    this.glyphInstanceBuf = device.createBuffer({
      size: this.glyphInstanceCap,
      usage: GPU_BUFFER_USAGE_VERTEX | GPU_BUFFER_USAGE_COPY_DST,
    });

    const blend = {
      color: { srcFactor: "src-alpha", dstFactor: "one-minus-src-alpha", operation: "add" },
      alpha: { srcFactor: "one", dstFactor: "one-minus-src-alpha", operation: "add" },
    };

    const solidMod = device.createShaderModule({ code: WGSL_SOLID });
    this.solidPipeline = device.createRenderPipeline({
      layout: "auto",
      vertex: {
        module: solidMod,
        entryPoint: "vs",
        buffers: [
          {
            arrayStride: 8,
            stepMode: "vertex",
            attributes: [{ shaderLocation: 0, offset: 0, format: "float32x2" }],
          },
          {
            arrayStride: SOLID_FLOATS_PER_INSTANCE * 4,
            stepMode: "instance",
            attributes: [
              { shaderLocation: 1, offset: 0, format: "float32x4" },
              { shaderLocation: 2, offset: 16, format: "float32x4" },
              { shaderLocation: 3, offset: 32, format: "float32" },
            ],
          },
        ],
      },
      fragment: {
        module: solidMod,
        entryPoint: "fs",
        targets: [{ format, blend }],
      },
      primitive: { topology: "triangle-list" },
    });

    this.solidBindGroup = device.createBindGroup({
      layout: this.solidPipeline.getBindGroupLayout(0),
      entries: [{ binding: 0, resource: { buffer: this.uniformBuf } }],
    });

    const glyphMod = device.createShaderModule({ code: WGSL_GLYPH });
    this.glyphPipeline = device.createRenderPipeline({
      layout: "auto",
      vertex: {
        module: glyphMod,
        entryPoint: "vs",
        buffers: [
          {
            arrayStride: 8,
            stepMode: "vertex",
            attributes: [{ shaderLocation: 0, offset: 0, format: "float32x2" }],
          },
          {
            arrayStride: GLYPH_FLOATS_PER_INSTANCE * 4,
            stepMode: "instance",
            attributes: [
              { shaderLocation: 1, offset: 0, format: "float32x4" },
              { shaderLocation: 2, offset: 16, format: "float32x4" },
              { shaderLocation: 3, offset: 32, format: "float32x4" },
              { shaderLocation: 4, offset: 48, format: "float32" },
            ],
          },
        ],
      },
      fragment: {
        module: glyphMod,
        entryPoint: "fs",
        targets: [{ format, blend }],
      },
      primitive: { topology: "triangle-list" },
    });

    this.sampler = device.createSampler({ magFilter: "nearest", minFilter: "nearest" });
  }

  static async create(
    onLost: (reason: string) => void,
    opts?: WebGPUCreateOptions,
  ): Promise<WebGPUBackend | null> {
    if (typeof navigator === "undefined" || typeof document === "undefined") return null;
    const nav = navigator as unknown as GpuLikeNavigator;
    if (!nav.gpu || typeof nav.gpu.requestAdapter !== "function") return null;
    try {
      const adapter = await nav.gpu.requestAdapter();
      if (!adapter) return null;
      const isFallback = Boolean(adapter.isFallbackAdapter || adapter.info?.isFallbackAdapter);
      if (!opts?.allowFallback && isFallback) {
        return null;
      }
      const device = await adapter.requestDevice();
      const format = nav.gpu.getPreferredCanvasFormat();
      const canvas = document.createElement("canvas");
      canvas.width = 512;
      canvas.height = 512;
      const ctx = canvas.getContext("webgpu") as unknown as GpuLikeCanvasContext | null;
      if (!ctx || typeof ctx.configure !== "function") {
        device.destroy?.();
        return null;
      }
      return new WebGPUBackend(canvas, ctx, device, format, isFallback, onLost);
    } catch {
      return null;
    }
  }

  renderPane(frame: PaneRenderFrame, atlas: GlyphAtlas): boolean {
    if (this.lost) return false;
    const targetCtx = frame.canvas.getContext("2d");
    if (!targetCtx) return false;

    const { width, height } = this.builder.build(frame, atlas);
    if (frame.canvas.width !== width || frame.canvas.height !== height) {
      frame.canvas.width = width;
      frame.canvas.height = height;
    }
    if (this.canvas.width !== width || this.canvas.height !== height) {
      this.canvas.width = width;
      this.canvas.height = height;
    }

    this.syncAtlasTexture(atlas);
    this.device.queue.writeBuffer(this.uniformBuf, 0, new Float32Array([width, height, 0, 0]));

    const solidBytes = this.builder.solids.count * 4;
    if (solidBytes > this.solidInstanceCap) {
      this.solidInstanceBuf.destroy();
      this.solidInstanceCap = Math.max(this.solidInstanceCap * 2, solidBytes);
      this.solidInstanceBuf = this.device.createBuffer({
        size: this.solidInstanceCap,
        usage: GPU_BUFFER_USAGE_VERTEX | GPU_BUFFER_USAGE_COPY_DST,
      });
    }
    if (solidBytes > 0) {
      this.device.queue.writeBuffer(
        this.solidInstanceBuf,
        0,
        this.builder.solids.data.subarray(0, this.builder.solids.count),
      );
    }

    const glyphBytes = this.builder.glyphs.count * 4;
    if (glyphBytes > this.glyphInstanceCap) {
      this.glyphInstanceBuf.destroy();
      this.glyphInstanceCap = Math.max(this.glyphInstanceCap * 2, glyphBytes);
      this.glyphInstanceBuf = this.device.createBuffer({
        size: this.glyphInstanceCap,
        usage: GPU_BUFFER_USAGE_VERTEX | GPU_BUFFER_USAGE_COPY_DST,
      });
    }
    if (glyphBytes > 0) {
      this.device.queue.writeBuffer(
        this.glyphInstanceBuf,
        0,
        this.builder.glyphs.data.subarray(0, this.builder.glyphs.count),
      );
    }

    const bg = frame.palette.background;
    const encoder = this.device.createCommandEncoder();
    const pass = encoder.beginRenderPass({
      colorAttachments: [
        {
          view: this.ctx.getCurrentTexture().createView(),
          clearValue: { r: bg.r / 255, g: bg.g / 255, b: bg.b / 255, a: 1 },
          loadOp: "clear",
          storeOp: "store",
        },
      ],
    });

    const solidCount = this.builder.solidInstanceCount;
    if (solidCount > 0) {
      pass.setPipeline(this.solidPipeline);
      pass.setBindGroup(0, this.solidBindGroup);
      pass.setVertexBuffer(0, this.quadBuf);
      pass.setVertexBuffer(1, this.solidInstanceBuf);
      pass.draw(6, solidCount);
    }

    const glyphCount = this.builder.glyphInstanceCount;
    if (glyphCount > 0 && this.glyphBindGroup) {
      pass.setPipeline(this.glyphPipeline);
      pass.setBindGroup(0, this.glyphBindGroup);
      pass.setVertexBuffer(0, this.quadBuf);
      pass.setVertexBuffer(1, this.glyphInstanceBuf);
      pass.draw(6, glyphCount);
    }

    pass.end();
    this.device.queue.submit([encoder.finish()]);

    targetCtx.drawImage(this.canvas, 0, 0, width, height, 0, 0, width, height);
    return true;
  }

  dispose(): void {
    this.lost = true;
    this.quadBuf.destroy();
    this.uniformBuf.destroy();
    this.solidInstanceBuf.destroy();
    this.glyphInstanceBuf.destroy();
    this.atlasTex?.destroy();
    this.device.destroy?.();
  }

  private syncAtlasTexture(atlas: GlyphAtlas): void {
    const src = atlas.getSourceCanvas();
    if (!src) return;
    if (!this.atlasTex || this.atlasTexW !== atlas.width || this.atlasTexH !== atlas.height) {
      this.atlasTex?.destroy();
      this.atlasTexW = atlas.width;
      this.atlasTexH = atlas.height;
      this.atlasTex = this.device.createTexture({
        size: [atlas.width, atlas.height],
        format: "rgba8unorm",
        usage: GPU_TEX_USAGE_SAMPLED | GPU_TEX_USAGE_COPY_DST | GPU_TEX_USAGE_RENDER_ATTACHMENT,
      });
      this.glyphBindGroup = this.device.createBindGroup({
        layout: this.glyphPipeline.getBindGroupLayout(0),
        entries: [
          { binding: 0, resource: { buffer: this.uniformBuf } },
          { binding: 1, resource: this.atlasTex.createView() },
          { binding: 2, resource: this.sampler },
        ],
      });
      this.syncedAtlasGen = -1;
    }
    if (
      this.syncedAtlasGen !== atlas.atlasGeneration ||
      this.syncedDirtyVer !== atlas.dirtyVersion
    ) {
      this.device.queue.copyExternalImageToTexture(
        { source: src },
        { texture: this.atlasTex },
        [atlas.width, atlas.height],
      );
      this.syncedAtlasGen = atlas.atlasGeneration;
      this.syncedDirtyVer = atlas.dirtyVersion;
    }
  }
}
