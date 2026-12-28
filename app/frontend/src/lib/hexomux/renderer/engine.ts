import { Canvas2DBackend } from "./canvas2d-backend";
import { GlyphAtlas, type AtlasConfig, type CellMetrics } from "./glyph-atlas";
import type {
  PaneRenderFrame,
  PreferredBackend,
  RendererBackend,
  RendererBackendKind,
} from "./types-renderer";
import { WebGL2Backend } from "./webgl2-backend";
import { WebGPUBackend } from "./webgpu-backend";

export interface GridRendererDiagnostics {
  backend: RendererBackendKind;
  preferredBackend: PreferredBackend;
  contextLossCount: number;
  webglContextCount: number;
  atlasEntries: number;
  atlasWidth: number;
  atlasHeight: number;
  paneCount: number;
  renderCount: number;
}

declare global {
  interface Window {
    __rkGridRenderer?: GridRendererDiagnostics;
  }
}

export type PaneFrameProvider = () => PaneRenderFrame | null;

export class GridRendererEngine {
  readonly atlas: GlyphAtlas;
  private preferred: PreferredBackend;
  private backend: RendererBackend;
  private webgl2: WebGL2Backend | null = null;
  private webgpu: WebGPUBackend | null = null;
  private readonly canvas2d = new Canvas2DBackend();

  private readonly panes = new Map<string, PaneFrameProvider>();
  private readonly dirtyPanes = new Set<string>();
  private rafId: number | null = null;

  private contextLossCount = 0;
  private renderCount = 0;
  private webgpuProbing = false;
  private webgpuProbeDoneForAuto = false;
  private webgpuProbeDoneForExplicit = false;
  private disposed = false;
  private readonly listeners = new Set<(diag: GridRendererDiagnostics) => void>();

  constructor(preferred: PreferredBackend = "auto", atlasConfig?: Partial<AtlasConfig>) {
    this.preferred = preferred;
    this.atlas = new GlyphAtlas(atlasConfig);
    this.backend = this.selectSyncBackend(preferred);
    if (preferred === "auto" || preferred === "webgpu") {
      void this.probeWebGPU();
    }
    this.publishDiagnostics();
  }

  get activeBackend(): RendererBackendKind {
    return this.backend.kind;
  }

  get cellMetrics(): CellMetrics {
    return this.atlas.cellMetrics;
  }

  getDiagnostics(): GridRendererDiagnostics {
    return {
      backend: this.backend.kind,
      preferredBackend: this.preferred,
      contextLossCount: this.contextLossCount,
      webglContextCount: this.webgl2 && !this.webgl2.isContextLost ? 1 : 0,
      atlasEntries: this.atlas.entryCount,
      atlasWidth: this.atlas.width,
      atlasHeight: this.atlas.height,
      paneCount: this.panes.size,
      renderCount: this.renderCount,
    };
  }

  subscribeDiagnostics(cb: (diag: GridRendererDiagnostics) => void): () => void {
    this.listeners.add(cb);
    cb(this.getDiagnostics());
    return () => {
      this.listeners.delete(cb);
    };
  }

  configureAtlas(next: Partial<AtlasConfig>): boolean {
    const changed = this.atlas.configure(next);
    if (changed) {
      this.scheduleAllPanes();
      this.publishDiagnostics();
    }
    return changed;
  }

  setPreferredBackend(preferred: PreferredBackend): void {
    if (this.preferred === preferred) return;
    this.preferred = preferred;
    this.backend = this.selectSyncBackend(preferred);
    if (preferred === "auto" || preferred === "webgpu") {
      void this.probeWebGPU();
    }
    this.scheduleAllPanes();
    this.publishDiagnostics();
  }

  registerPane(paneId: string, provider: PaneFrameProvider): () => void {
    this.panes.set(paneId, provider);
    this.requestRender(paneId);
    this.publishDiagnostics();
    return () => {
      this.panes.delete(paneId);
      this.dirtyPanes.delete(paneId);
      this.publishDiagnostics();
    };
  }

  requestRender(paneId: string): void {
    if (this.disposed || !this.panes.has(paneId)) return;
    this.dirtyPanes.add(paneId);
    if (this.rafId === null) {
      const schedule =
        typeof requestAnimationFrame === "function"
          ? requestAnimationFrame
          : (fn: FrameRequestCallback) => setTimeout(() => fn(performance.now()), 0) as unknown as number;
      this.rafId = schedule(() => {
        this.rafId = null;
        this.flushDirtyPanes();
      });
    }
  }

  flushDirtyPanes(): void {
    if (this.disposed || this.dirtyPanes.size === 0) return;
    const ids = Array.from(this.dirtyPanes);
    this.dirtyPanes.clear();

    for (const id of ids) {
      const provider = this.panes.get(id);
      if (!provider) continue;
      const frame = provider();
      if (!frame) continue;
      const ok = this.backend.renderPane(frame, this.atlas);
      if (!ok && this.backend.kind !== "canvas2d") {
        // Immediate fallback to Canvas2D so zero blank frames occur.
        this.fallbackToCanvas2D("render failed on GPU backend");
        this.canvas2d.renderPane(frame, this.atlas);
      }
      this.renderCount++;
    }
    this.publishDiagnostics();
  }

  simulateContextLoss(): void {
    if (this.webgl2) {
      this.webgl2.simulateLoss();
    } else {
      this.handleWebGLContextLost();
    }
  }

  simulateContextRestored(): void {
    if (this.webgl2) {
      this.webgl2.simulateRestore();
    }
  }

  dispose(): void {
    this.disposed = true;
    if (this.rafId !== null) {
      if (typeof cancelAnimationFrame === "function") {
        cancelAnimationFrame(this.rafId);
      } else {
        clearTimeout(this.rafId);
      }
      this.rafId = null;
    }
    this.panes.clear();
    this.dirtyPanes.clear();
    this.webgl2?.dispose();
    this.webgl2 = null;
    this.webgpu?.dispose();
    this.webgpu = null;
    this.canvas2d.dispose();
  }

  private selectSyncBackend(preferred: PreferredBackend): RendererBackend {
    if (preferred === "canvas2d") {
      return this.canvas2d;
    }
    if (preferred === "webgpu" && this.webgpu) {
      return this.webgpu;
    }
    const allowSoftware = preferred === "webgl2";
    const gl = this.ensureWebGL2(allowSoftware);
    if (gl && !gl.isContextLost) {
      return gl;
    }
    return this.canvas2d;
  }

  private ensureWebGL2(allowSoftware: boolean): WebGL2Backend | null {
    if (this.webgl2) {
      if (!allowSoftware && this.webgl2.isSoftwareRenderer) {
        this.webgl2.dispose();
        this.webgl2 = null;
        return null;
      }
      return this.webgl2;
    }
    this.webgl2 = WebGL2Backend.create(
      {
        onContextLost: () => this.handleWebGLContextLost(),
        onContextRestored: () => this.handleWebGLContextRestored(),
      },
      { allowSoftware },
    );
    return this.webgl2;
  }

  private async probeWebGPU(): Promise<void> {
    if (this.disposed || this.webgpu || this.webgpuProbing) return;
    const allowFallback = this.preferred === "webgpu";
    if (!allowFallback && this.webgpuProbeDoneForAuto) return;
    if (allowFallback && this.webgpuProbeDoneForExplicit) return;

    this.webgpuProbing = true;
    const gpu = await WebGPUBackend.create(
      (reason) => {
        console.warn(`rk: grid WebGPU device lost (${reason}) — falling back`);
        this.contextLossCount++;
        this.webgpu = null;
        if (!this.disposed && this.backend.kind === "webgpu") {
          this.backend = this.selectSyncBackend(this.preferred === "webgpu" ? "auto" : this.preferred);
          this.scheduleAllPanes();
          this.publishDiagnostics();
        }
      },
      { allowFallback },
    );
    this.webgpuProbing = false;
    if (allowFallback) {
      this.webgpuProbeDoneForExplicit = true;
    } else {
      this.webgpuProbeDoneForAuto = true;
    }
    if (!gpu || this.disposed) {
      gpu?.dispose();
      return;
    }
    this.webgpu = gpu;
    if (
      this.preferred === "webgpu" ||
      (this.preferred === "auto" && !gpu.isFallbackAdapter)
    ) {
      this.backend = gpu;
      this.scheduleAllPanes();
      this.publishDiagnostics();
    }
  }

  private handleWebGLContextLost(): void {
    this.contextLossCount++;
    console.warn(
      `rk: grid WebGL2 context lost (loss #${this.contextLossCount}) — falling back to Canvas2D`,
    );
    this.fallbackToCanvas2D("webglcontextlost");
  }

  private handleWebGLContextRestored(): void {
    if (this.disposed) return;
    if (this.preferred === "canvas2d") return;
    if (this.webgl2 && !this.webgl2.isContextLost) {
      this.backend = this.webgl2;
      this.scheduleAllPanes();
      this.publishDiagnostics();
    }
  }

  private fallbackToCanvas2D(_reason: string): void {
    this.backend = this.canvas2d;
    this.scheduleAllPanes();
    this.publishDiagnostics();
  }

  private scheduleAllPanes(): void {
    for (const id of this.panes.keys()) {
      this.requestRender(id);
    }
  }

  private publishDiagnostics(): void {
    const diag = this.getDiagnostics();
    if (typeof window !== "undefined") {
      window.__rkGridRenderer = diag;
    }
    for (const cb of this.listeners) {
      cb(diag);
    }
  }
}

let sharedEngine: GridRendererEngine | null = null;
let sharedRefCount = 0;

export function acquireGridRendererEngine(): GridRendererEngine {
  if (!sharedEngine) {
    sharedEngine = new GridRendererEngine("auto");
  }
  sharedRefCount++;
  return sharedEngine;
}

export function releaseGridRendererEngine(): void {
  if (sharedRefCount > 0) sharedRefCount--;
  if (sharedRefCount === 0 && sharedEngine) {
    sharedEngine.dispose();
    sharedEngine = null;
  }
}

export function getActiveGridRendererEngine(): GridRendererEngine | null {
  return sharedEngine;
}
