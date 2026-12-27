import { CellAttr, CellContentKind, CellWidth, type CursorShape } from "../types";
import { cellText, type GlyphAtlas } from "./glyph-atlas";
import { blendRgb, type RGBTuple } from "./palette";
import type { PaneRenderFrame } from "./types-renderer";

export const SOLID_FLOATS_PER_INSTANCE = 9;
export const GLYPH_FLOATS_PER_INSTANCE = 13;

export const SOLID_KIND_RECT = 0;
export const SOLID_KIND_CURLY = 1;
export const SOLID_KIND_DOTTED = 2;
export const SOLID_KIND_DASHED = 3;

class FloatGrowBuffer {
  data: Float32Array;
  count = 0;

  constructor(initialFloats: number) {
    this.data = new Float32Array(initialFloats);
  }

  reset(): void {
    this.count = 0;
  }

  ensure(extraFloats: number): void {
    const needed = this.count + extraFloats;
    if (needed <= this.data.length) return;
    let nextLen = this.data.length * 2;
    while (nextLen < needed) nextLen *= 2;
    const next = new Float32Array(nextLen);
    next.set(this.data.subarray(0, this.count));
    this.data = next;
  }

  pushSolid(
    x: number,
    y: number,
    w: number,
    h: number,
    c: RGBTuple,
    alpha: number,
    kind: number,
  ): void {
    this.ensure(SOLID_FLOATS_PER_INSTANCE);
    const d = this.data;
    let i = this.count;
    d[i++] = x;
    d[i++] = y;
    d[i++] = w;
    d[i++] = h;
    d[i++] = c.r / 255;
    d[i++] = c.g / 255;
    d[i++] = c.b / 255;
    d[i++] = alpha;
    d[i++] = kind;
    this.count = i;
  }

  pushGlyph(
    x: number,
    y: number,
    w: number,
    h: number,
    u0: number,
    v0: number,
    u1: number,
    v1: number,
    c: RGBTuple,
    alpha: number,
    isColorGlyph: boolean,
  ): void {
    this.ensure(GLYPH_FLOATS_PER_INSTANCE);
    const d = this.data;
    let i = this.count;
    d[i++] = x;
    d[i++] = y;
    d[i++] = w;
    d[i++] = h;
    d[i++] = u0;
    d[i++] = v0;
    d[i++] = u1;
    d[i++] = v1;
    d[i++] = c.r / 255;
    d[i++] = c.g / 255;
    d[i++] = c.b / 255;
    d[i++] = alpha;
    d[i++] = isColorGlyph ? 1 : 0;
    this.count = i;
  }
}

export class PaneInstanceBuilder {
  readonly solids = new FloatGrowBuffer(4096 * SOLID_FLOATS_PER_INSTANCE);
  readonly glyphs = new FloatGrowBuffer(4096 * GLYPH_FLOATS_PER_INSTANCE);

  get solidInstanceCount(): number {
    return this.solids.count / SOLID_FLOATS_PER_INSTANCE;
  }

  get glyphInstanceCount(): number {
    return this.glyphs.count / GLYPH_FLOATS_PER_INSTANCE;
  }

  build(frame: PaneRenderFrame, atlas: GlyphAtlas): { width: number; height: number } {
    const startGen = atlas.atlasGeneration;
    const dims = this.buildOnce(frame, atlas);
    // If rasterizing glyphs caused the atlas to grow or compact mid-frame,
    // earlier glyph instances in this pass carry stale UVs — rebuild once so
    // the entire frame aligns to the current atlas generation.
    if (atlas.atlasGeneration !== startGen) {
      return this.buildOnce(frame, atlas);
    }
    return dims;
  }

  private buildOnce(frame: PaneRenderFrame, atlas: GlyphAtlas): { width: number; height: number } {
    this.solids.reset();
    this.glyphs.reset();

    const metrics = atlas.cellMetrics;
    const cw = metrics.cellWidthPx;
    const ch = metrics.cellHeightPx;
    const dpr = metrics.dpr;
    const targetW = Math.max(1, frame.cols * cw);
    const targetH = Math.max(1, frame.rows * ch);
    const pal = frame.palette;
    const rowCount = Math.min(frame.rows, frame.rowsData.length);
    const thickness = Math.max(1, Math.round(dpr));

    for (let r = 0; r < rowCount; r++) {
      const row = frame.rowsData[r];
      const y = r * ch;
      const sel = frame.getSelectionForRow?.(r) ?? null;
      const matches = frame.getMatchesForRow?.(r) ?? null;
      const colCount = Math.min(frame.cols, row.cells.length);

      for (let c = 0; c < colCount; c++) {
        const cell = row.cells[c];
        const x = c * cw;
        const resolved = pal.resolveCell(cell.style, frame.modes);

        let bg = resolved.bg;
        let fg = resolved.fg;
        let fgAlpha = resolved.fgAlpha;

        const isSelected = sel !== null && c >= sel.startCol && c <= sel.endCol;
        if (isSelected) {
          bg = pal.selectionBackground;
          fg = pal.selectionForeground;
          fgAlpha = 1;
        } else if (matches && matches.length > 0) {
          for (let m = 0; m < matches.length; m++) {
            const match = matches[m];
            if (c >= match.startCol && c <= match.endCol) {
              bg = match.isActive
                ? blendRgb(pal.activeMatchHighlight, bg, 0.5)
                : blendRgb(pal.matchHighlight, bg, 0.35);
              break;
            }
          }
        }

        const isBlockCursor =
          frame.cursorVisibleNow &&
          frame.focused &&
          frame.cursor.shape === "block" &&
          frame.cursor.row === r &&
          frame.cursor.col === c;

        if (isBlockCursor) {
          bg = pal.cursorColor;
          fg = pal.cursorText;
          fgAlpha = 1;
        }

        if (
          bg.r !== pal.background.r ||
          bg.g !== pal.background.g ||
          bg.b !== pal.background.b
        ) {
          this.solids.pushSolid(x, y, cw, ch, bg, 1, SOLID_KIND_RECT);
        }

        const isHoveredLink =
          frame.hoveredHyperlinkId !== 0 && cell.style.hyperlinkId === frame.hoveredHyperlinkId;
        const attrs = cell.style.attrs;
        const span = cell.width === CellWidth.Wide ? 2 : 1;
        const cellW = span * cw;

        if (
          cell.width !== CellWidth.SpacerTail &&
          cell.width !== CellWidth.SpacerHead &&
          cell.contentKind !== CellContentKind.Empty &&
          fgAlpha > 0 &&
          ((attrs & CellAttr.Blink) === 0 || frame.blinkVisible)
        ) {
          const text = cellText(cell);
          if (text) {
            const bold = (attrs & CellAttr.Bold) !== 0;
            const italic = (attrs & CellAttr.Italic) !== 0;
            const entry = atlas.getOrRasterize(text, bold, italic, cell.width);
            if (entry) {
              this.glyphs.pushGlyph(
                x,
                y,
                entry.width,
                entry.height,
                entry.u0,
                entry.v0,
                entry.u1,
                entry.v1,
                fg,
                fgAlpha,
                entry.isColorGlyph,
              );
            }
          }
        }

        if (
          cell.width !== CellWidth.SpacerTail &&
          cell.width !== CellWidth.SpacerHead
        ) {
          const ulY = Math.min(y + ch - thickness, Math.round(y + metrics.baselinePx + 2 * dpr));
          if ((attrs & CellAttr.UnderlineDouble) !== 0) {
            this.solids.pushSolid(x, ulY - thickness, cellW, thickness, resolved.underline, 1, SOLID_KIND_RECT);
            this.solids.pushSolid(
              x,
              Math.min(y + ch - thickness, ulY + thickness),
              cellW,
              thickness,
              resolved.underline,
              1,
              SOLID_KIND_RECT,
            );
          } else if ((attrs & CellAttr.UnderlineCurly) !== 0) {
            const curlyH = Math.max(thickness * 3, Math.round(4 * dpr));
            this.solids.pushSolid(
              x,
              Math.min(y + ch - curlyH, ulY - thickness),
              cellW,
              curlyH,
              resolved.underline,
              1,
              SOLID_KIND_CURLY,
            );
          } else if ((attrs & CellAttr.UnderlineDotted) !== 0) {
            this.solids.pushSolid(x, ulY, cellW, thickness, resolved.underline, 1, SOLID_KIND_DOTTED);
          } else if ((attrs & CellAttr.UnderlineDashed) !== 0) {
            this.solids.pushSolid(x, ulY, cellW, thickness, resolved.underline, 1, SOLID_KIND_DASHED);
          } else if ((attrs & CellAttr.UnderlineSingle) !== 0 || isHoveredLink) {
            this.solids.pushSolid(x, ulY, cellW, thickness, resolved.underline, 1, SOLID_KIND_RECT);
          }

          if ((attrs & CellAttr.Strikethrough) !== 0) {
            this.solids.pushSolid(x, Math.round(y + ch * 0.52), cellW, thickness, fg, fgAlpha || 1, SOLID_KIND_RECT);
          }
          if ((attrs & CellAttr.Overline) !== 0) {
            this.solids.pushSolid(x, y, cellW, thickness, fg, fgAlpha || 1, SOLID_KIND_RECT);
          }
        }
      }
    }

    if (
      frame.cursorVisibleNow &&
      frame.cursor.row < frame.rows &&
      frame.cursor.col < frame.cols &&
      !(frame.focused && frame.cursor.shape === "block")
    ) {
      const cx = frame.cursor.col * cw;
      const cy = frame.cursor.row * ch;
      const line = Math.max(1, Math.round(2 * dpr));
      const shape: CursorShape =
        !frame.focused && frame.cursor.shape === "block" ? "hollowBlock" : frame.cursor.shape;
      if (shape === "underline") {
        this.solids.pushSolid(cx, cy + ch - line, cw, line, pal.cursorColor, 1, SOLID_KIND_RECT);
      } else if (shape === "bar") {
        this.solids.pushSolid(cx, cy, line, ch, pal.cursorColor, 1, SOLID_KIND_RECT);
      } else if (shape === "hollowBlock") {
        const bw = thickness;
        this.solids.pushSolid(cx, cy, cw, bw, pal.cursorColor, 1, SOLID_KIND_RECT);
        this.solids.pushSolid(cx, cy + ch - bw, cw, bw, pal.cursorColor, 1, SOLID_KIND_RECT);
        this.solids.pushSolid(cx, cy, bw, ch, pal.cursorColor, 1, SOLID_KIND_RECT);
        this.solids.pushSolid(cx + cw - bw, cy, bw, ch, pal.cursorColor, 1, SOLID_KIND_RECT);
      }
    }

    return { width: targetW, height: targetH };
  }
}
