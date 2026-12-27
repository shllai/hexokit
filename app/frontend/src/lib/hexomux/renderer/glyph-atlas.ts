import { CellContentKind, CellWidth, type GridCell } from "../types";

export const DEFAULT_TERMINAL_FONT_FAMILY =
  '"MonaspiceNe Nerd Font Mono", ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace';

export const INITIAL_ATLAS_SIZE = 1024;
export const MAX_ATLAS_SIZE = 2048;

export interface AtlasConfig {
  fontFamily: string;
  fontSizeCss: number;
  dpr: number;
}

export interface CellMetrics {
  cellWidthCss: number;
  cellHeightCss: number;
  baselineCss: number;
  cellWidthPx: number;
  cellHeightPx: number;
  baselinePx: number;
  dpr: number;
}

export interface GlyphEntry {
  key: string;
  /** Atlas pixel coordinates */
  x: number;
  y: number;
  width: number;
  height: number;
  /** Normalized UV coordinates in [0, 1] */
  u0: number;
  v0: number;
  u1: number;
  v1: number;
  /** True for color emoji / multi-codepoint pictorial clusters */
  isColorGlyph: boolean;
  /** Width in grid cells (1 or 2) */
  cellSpan: 1 | 2;
}

const COLOR_EMOJI_RE = /[\p{Extended_Pictographic}\u{1F1E6}-\u{1F1FF}\uFE0F]/u;

export function isColorEmojiText(text: string): boolean {
  return COLOR_EMOJI_RE.test(text);
}

export function cellText(cell: GridCell): string {
  switch (cell.contentKind) {
    case CellContentKind.Empty:
      return "";
    case CellContentKind.ASCII:
    case CellContentKind.Rune:
      return String.fromCodePoint(cell.charCode);
    case CellContentKind.Grapheme:
      return cell.grapheme;
  }
}

export function glyphCacheKey(
  text: string,
  bold: boolean,
  italic: boolean,
  wide: boolean,
): string {
  return `${text}\0${bold ? 1 : 0}${italic ? 1 : 0}${wide ? 2 : 1}`;
}

export class GlyphAtlas {
  private config: AtlasConfig;
  private metrics: CellMetrics;
  private canvas: HTMLCanvasElement | null = null;
  private ctx: CanvasRenderingContext2D | null = null;
  private atlasWidth = INITIAL_ATLAS_SIZE;
  private atlasHeight = INITIAL_ATLAS_SIZE;

  private shelfX = 1;
  private shelfY = 1;
  private shelfRowHeight = 0;

  private readonly entries = new Map<string, GlyphEntry>();
  private generation = 1;
  private gpuSyncVersion = 0;

  constructor(config?: Partial<AtlasConfig>) {
    this.config = {
      fontFamily: config?.fontFamily ?? DEFAULT_TERMINAL_FONT_FAMILY,
      fontSizeCss: config?.fontSizeCss ?? 13,
      dpr: Math.max(1, config?.dpr ?? 1),
    };
    this.initCanvas(INITIAL_ATLAS_SIZE, INITIAL_ATLAS_SIZE);
    this.metrics = this.measureMetrics();
  }

  get width(): number {
    return this.atlasWidth;
  }

  get height(): number {
    return this.atlasHeight;
  }

  get atlasGeneration(): number {
    return this.generation;
  }

  get dirtyVersion(): number {
    return this.gpuSyncVersion;
  }

  get entryCount(): number {
    return this.entries.size;
  }

  get cellMetrics(): CellMetrics {
    return this.metrics;
  }

  getConfig(): AtlasConfig {
    return this.config;
  }

  getSourceCanvas(): HTMLCanvasElement | null {
    return this.canvas;
  }

  configure(next: Partial<AtlasConfig>): boolean {
    const merged: AtlasConfig = {
      fontFamily: next.fontFamily ?? this.config.fontFamily,
      fontSizeCss: Math.max(6, Math.min(48, next.fontSizeCss ?? this.config.fontSizeCss)),
      dpr: Math.max(1, next.dpr ?? this.config.dpr),
    };
    if (
      merged.fontFamily === this.config.fontFamily &&
      merged.fontSizeCss === this.config.fontSizeCss &&
      merged.dpr === this.config.dpr
    ) {
      return false;
    }
    this.config = merged;
    this.resetAtlas(INITIAL_ATLAS_SIZE, INITIAL_ATLAS_SIZE);
    this.metrics = this.measureMetrics();
    return true;
  }

  invalidate(): void {
    this.resetAtlas(this.atlasWidth, this.atlasHeight);
  }

  getOrRasterize(
    text: string,
    bold: boolean,
    italic: boolean,
    width: CellWidth,
  ): GlyphEntry | null {
    if (!text) return null;
    const isWide = width === CellWidth.Wide;
    const key = glyphCacheKey(text, bold, italic, isWide);
    const existing = this.entries.get(key);
    if (existing) {
      // Refresh LRU order
      this.entries.delete(key);
      this.entries.set(key, existing);
      return existing;
    }

    const cellSpan: 1 | 2 = isWide ? 2 : 1;
    const glyphW = Math.max(1, this.metrics.cellWidthPx * cellSpan);
    const glyphH = Math.max(1, this.metrics.cellHeightPx);
    const pad = 1;

    if (this.shelfX + glyphW + pad > this.atlasWidth) {
      this.shelfX = 1;
      this.shelfY += this.shelfRowHeight + pad;
      this.shelfRowHeight = 0;
    }

    if (this.shelfY + glyphH + pad > this.atlasHeight) {
      if (this.atlasWidth < MAX_ATLAS_SIZE) {
        this.growAtlas(MAX_ATLAS_SIZE, MAX_ATLAS_SIZE);
      } else {
        this.evictAndCompact();
      }
      if (this.shelfX + glyphW + pad > this.atlasWidth) {
        this.shelfX = 1;
        this.shelfY += this.shelfRowHeight + pad;
        this.shelfRowHeight = 0;
      }
    }

    const x = this.shelfX;
    const y = this.shelfY;
    this.shelfX += glyphW + pad;
    if (glyphH > this.shelfRowHeight) {
      this.shelfRowHeight = glyphH;
    }

    const isColorGlyph = isColorEmojiText(text);
    this.rasterizeInto(text, x, y, glyphW, glyphH, bold, italic, isColorGlyph);

    const entry: GlyphEntry = {
      key,
      x,
      y,
      width: glyphW,
      height: glyphH,
      u0: x / this.atlasWidth,
      v0: y / this.atlasHeight,
      u1: (x + glyphW) / this.atlasWidth,
      v1: (y + glyphH) / this.atlasHeight,
      isColorGlyph,
      cellSpan,
    };
    this.entries.set(key, entry);
    this.gpuSyncVersion++;
    return entry;
  }

  readPixels(): Uint8ClampedArray | null {
    if (!this.ctx) return null;
    try {
      return this.ctx.getImageData(0, 0, this.atlasWidth, this.atlasHeight).data;
    } catch {
      return null;
    }
  }

  private initCanvas(width: number, height: number): void {
    this.atlasWidth = width;
    this.atlasHeight = height;
    if (typeof document !== "undefined") {
      const canvas = document.createElement("canvas");
      canvas.width = width;
      canvas.height = height;
      this.canvas = canvas;
      try {
        this.ctx = canvas.getContext("2d", { willReadFrequently: true });
      } catch {
        this.ctx = null;
      }
    } else {
      this.canvas = null;
      this.ctx = null;
    }
  }

  private resetAtlas(width: number, height: number): void {
    this.entries.clear();
    this.shelfX = 1;
    this.shelfY = 1;
    this.shelfRowHeight = 0;
    this.generation++;
    this.gpuSyncVersion++;
    if (width !== this.atlasWidth || height !== this.atlasHeight || !this.canvas) {
      this.initCanvas(width, height);
    } else if (this.ctx) {
      this.ctx.clearRect(0, 0, width, height);
    }
  }

  private growAtlas(newWidth: number, newHeight: number): void {
    const prevCanvas = this.canvas;
    const prevWidth = this.atlasWidth;
    const prevHeight = this.atlasHeight;
    this.initCanvas(newWidth, newHeight);
    if (this.ctx && prevCanvas) {
      try {
        this.ctx.drawImage(prevCanvas, 0, 0);
      } catch {
        // Ignore in stubbed environments
      }
    }
    // Recompute UVs for existing entries against new dimensions
    if (prevWidth !== newWidth || prevHeight !== newHeight) {
      for (const entry of this.entries.values()) {
        entry.u0 = entry.x / newWidth;
        entry.v0 = entry.y / newHeight;
        entry.u1 = (entry.x + entry.width) / newWidth;
        entry.v1 = (entry.y + entry.height) / newHeight;
      }
    }
    this.generation++;
    this.gpuSyncVersion++;
  }

  private evictAndCompact(): void {
    // Simple full shelf reset when max atlas capacity (~20k glyphs) saturates.
    // Active cells re-rasterize lazily on the very next frame.
    this.resetAtlas(this.atlasWidth, this.atlasHeight);
  }

  private measureMetrics(): CellMetrics {
    const { fontSizeCss, fontFamily, dpr } = this.config;
    const fallbackWidthCss = Math.max(5, Math.ceil(fontSizeCss * 0.6));
    const fallbackHeightCss = Math.max(10, Math.ceil(fontSizeCss * 1.35));
    const fallbackBaselineCss = Math.ceil(fontSizeCss * 1.05);

    if (!this.ctx) {
      return {
        cellWidthCss: fallbackWidthCss,
        cellHeightCss: fallbackHeightCss,
        baselineCss: fallbackBaselineCss,
        cellWidthPx: Math.round(fallbackWidthCss * dpr),
        cellHeightPx: Math.round(fallbackHeightCss * dpr),
        baselinePx: Math.round(fallbackBaselineCss * dpr),
        dpr,
      };
    }

    this.ctx.font = `${fontSizeCss}px ${fontFamily}`;
    const m = this.ctx.measureText("W");
    const measuredW = m.width > 0 ? m.width : fallbackWidthCss;
    const ascent =
      m.fontBoundingBoxAscent && m.fontBoundingBoxAscent > 0
        ? m.fontBoundingBoxAscent
        : fontSizeCss * 0.95;
    const descent =
      m.fontBoundingBoxDescent && m.fontBoundingBoxDescent > 0
        ? m.fontBoundingBoxDescent
        : fontSizeCss * 0.35;

    const cellWidthCss = Math.max(4, Math.round(measuredW * 100) / 100);
    const cellHeightCss = Math.max(10, Math.ceil(ascent + descent));
    const baselineCss = Math.ceil(ascent);

    const cellWidthPx = Math.max(4, Math.round(cellWidthCss * dpr));
    const cellHeightPx = Math.max(10, Math.round(cellHeightCss * dpr));
    const baselinePx = Math.max(6, Math.round(baselineCss * dpr));

    return {
      cellWidthCss,
      cellHeightCss,
      baselineCss,
      cellWidthPx,
      cellHeightPx,
      baselinePx,
      dpr,
    };
  }

  private rasterizeInto(
    text: string,
    x: number,
    y: number,
    w: number,
    h: number,
    bold: boolean,
    italic: boolean,
    isColorGlyph: boolean,
  ): void {
    const ctx = this.ctx;
    if (!ctx) return;

    const { fontSizeCss, fontFamily, dpr } = this.config;
    const fontPx = fontSizeCss * dpr;
    const stylePrefix = `${italic ? "italic " : ""}${bold ? "bold " : ""}`;
    ctx.save();
    ctx.beginPath();
    ctx.rect(x, y, w, h);
    ctx.clip();
    ctx.clearRect(x, y, w, h);
    ctx.font = `${stylePrefix}${fontPx}px ${fontFamily}`;
    ctx.textBaseline = "alphabetic";
    ctx.textAlign = "left";
    // Monochrome glyphs rasterize white so GPU shaders tint with arbitrary fg RGB;
    // color emoji rasterize with standard fillStyle (Chromium preserves color bitmaps).
    ctx.fillStyle = isColorGlyph ? "#000000" : "#ffffff";
    ctx.fillText(text, x, y + this.metrics.baselinePx);
    ctx.restore();
  }
}
