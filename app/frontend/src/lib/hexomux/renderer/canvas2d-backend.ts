import {
  CellAttr,
  CellContentKind,
  CellWidth,
  TerminalMode,
  type CursorShape,
} from "../types";
import { cellText, type GlyphAtlas } from "./glyph-atlas";
import { blendRgb, rgbToCss, type ResolvedPalette, type RGBTuple } from "./palette";
import type { PaneRenderFrame, RendererBackend } from "./types-renderer";

const UL_MASK =
  CellAttr.UnderlineSingle |
  CellAttr.UnderlineDouble |
  CellAttr.UnderlineCurly |
  CellAttr.UnderlineDotted |
  CellAttr.UnderlineDashed;

const MAX_COLOR_CSS_CACHE = 4096;

function cssColorCached(
  cache: Map<number, string>,
  rgb: RGBTuple,
  alpha: number,
): string {
  const alphaKey = alpha >= 0.999 ? 255 : Math.round(alpha * 254);
  const key = ((rgb.r & 0xff) << 24) | ((rgb.g & 0xff) << 16) | ((rgb.b & 0xff) << 8) | alphaKey;
  let s = cache.get(key);
  if (s === undefined) {
    if (cache.size >= MAX_COLOR_CSS_CACHE) {
      cache.clear();
    }
    s = rgbToCss(rgb, alpha);
    cache.set(key, s);
  }
  return s;
}

function drawUnderline(
  ctx: CanvasRenderingContext2D,
  attrs: number,
  color: string,
  x: number,
  y: number,
  w: number,
  h: number,
  baselinePx: number,
  dpr: number,
  isHoveredLink: boolean,
): void {
  const thickness = Math.max(1, Math.round(dpr));
  const ulY = Math.min(y + h - thickness, Math.round(y + baselinePx + 2 * dpr));
  ctx.fillStyle = color;
  ctx.strokeStyle = color;

  if ((attrs & CellAttr.UnderlineDouble) !== 0) {
    ctx.fillRect(x, ulY - thickness, w, thickness);
    ctx.fillRect(x, Math.min(y + h - thickness, ulY + thickness), w, thickness);
  } else if ((attrs & CellAttr.UnderlineCurly) !== 0) {
    ctx.save();
    ctx.lineWidth = thickness;
    ctx.beginPath();
    const amp = Math.max(1.2, 1.5 * dpr);
    const waveLen = Math.max(4, 6 * dpr);
    const step = Math.max(1, Math.floor(dpr));
    for (let dx = 0; dx <= w; dx += step) {
      const py = ulY + Math.sin(((x + dx) / waveLen) * Math.PI * 2) * amp;
      if (dx === 0) ctx.moveTo(x + dx, py);
      else ctx.lineTo(x + dx, py);
    }
    ctx.stroke();
    ctx.restore();
  } else if ((attrs & CellAttr.UnderlineDotted) !== 0) {
    const dot = Math.max(1, Math.round(2 * dpr));
    for (let dx = 0; dx < w; dx += dot * 2) {
      ctx.fillRect(x + dx, ulY, Math.min(dot, w - dx), thickness);
    }
  } else if ((attrs & CellAttr.UnderlineDashed) !== 0) {
    const dash = Math.max(2, Math.round(4 * dpr));
    const gap = Math.max(2, Math.round(2 * dpr));
    for (let dx = 0; dx < w; dx += dash + gap) {
      ctx.fillRect(x + dx, ulY, Math.min(dash, w - dx), thickness);
    }
  } else if ((attrs & CellAttr.UnderlineSingle) !== 0 || isHoveredLink) {
    ctx.fillRect(x, ulY, w, thickness);
  }
}

function drawCursor(
  ctx: CanvasRenderingContext2D,
  shape: CursorShape,
  focused: boolean,
  x: number,
  y: number,
  w: number,
  h: number,
  dpr: number,
  palette: ResolvedPalette,
): void {
  const effectiveShape: CursorShape = !focused && shape === "block" ? "hollowBlock" : shape;
  const line = Math.max(1, Math.round(2 * dpr));
  ctx.fillStyle = rgbToCss(palette.cursorColor);
  ctx.strokeStyle = rgbToCss(palette.cursorColor);

  switch (effectiveShape) {
    case "block":
      ctx.fillRect(x, y, w, h);
      break;
    case "underline":
      ctx.fillRect(x, y + h - line, w, line);
      break;
    case "bar":
      ctx.fillRect(x, y, line, h);
      break;
    case "hollowBlock": {
      const bw = Math.max(1, Math.round(dpr));
      ctx.lineWidth = bw;
      ctx.strokeRect(x + bw / 2, y + bw / 2, Math.max(1, w - bw), Math.max(1, h - bw));
      break;
    }
  }
}

export class Canvas2DBackend implements RendererBackend {
  readonly kind = "canvas2d" as const;
  private readonly colorCssCache = new Map<number, string>();
  private readonly letterSpacingCache = new Map<string, string>();

  private getLetterSpacing(
    ctx: CanvasRenderingContext2D,
    font: string,
    cw: number,
  ): string {
    const key = `${cw}\0${font}`;
    let cached = this.letterSpacingCache.get(key);
    if (cached !== undefined) return cached;
    ctx.font = font;
    const sample = ctx.measureText("MMMMMMMMMM");
    const adv = sample.width > 0 ? sample.width / 10 : cw;
    const delta = cw - adv;
    cached = Math.abs(delta) > 0.01 ? `${delta.toFixed(3)}px` : "0px";
    this.letterSpacingCache.set(key, cached);
    return cached;
  }

  renderPane(frame: PaneRenderFrame, atlas: GlyphAtlas): boolean {
    const ctx = frame.canvas.getContext("2d");
    if (!ctx) return false;

    const metrics = atlas.cellMetrics;
    const cfg = atlas.getConfig();
    const cw = metrics.cellWidthPx;
    const ch = metrics.cellHeightPx;
    const targetW = Math.max(1, frame.cols * cw);
    const targetH = Math.max(1, frame.rows * ch);

    if (frame.canvas.width !== targetW || frame.canvas.height !== targetH) {
      frame.canvas.width = targetW;
      frame.canvas.height = targetH;
    }

    const pal = frame.palette;
    const reverseScreen = (frame.modes & TerminalMode.ReverseVideo) !== 0;
    const defaultBgTuple = reverseScreen ? pal.foreground : pal.background;
    const defaultFgTuple = reverseScreen ? pal.background : pal.foreground;
    const defaultBgCss = cssColorCached(this.colorCssCache, pal.background, 1);

    ctx.fillStyle = defaultBgCss;
    ctx.fillRect(0, 0, targetW, targetH);
    ctx.textBaseline = "alphabetic";
    ctx.textAlign = "left";

    const fontPx = cfg.fontSizeCss * metrics.dpr;
    const normalFont = `${fontPx}px ${cfg.fontFamily}`;
    const boldFont = `bold ${fontPx}px ${cfg.fontFamily}`;
    const italicFont = `italic ${fontPx}px ${cfg.fontFamily}`;
    const boldItalicFont = `italic bold ${fontPx}px ${cfg.fontFamily}`;
    const supportsLetterSpacing = "letterSpacing" in ctx;

    let lastFont = "";
    let lastFillStyle = defaultBgCss;
    let lastLetterSpacing = "0px";
    const rowCount = Math.min(frame.rows, frame.rowsData.length);
    const baselineYOffset = metrics.baselinePx;
    const cursorRow = frame.cursor.row;
    const cursorCol = frame.cursor.col;
    const checkBlockCursor =
      frame.cursorVisibleNow && frame.focused && frame.cursor.shape === "block";

    for (let r = 0; r < rowCount; r++) {
      const row = frame.rowsData[r];
      const y = r * ch;
      const sel = frame.getSelectionForRow?.(r) ?? null;
      const matches = frame.getMatchesForRow?.(r) ?? null;
      const colCount = Math.min(frame.cols, row.cells.length);
      const isCursorRow = checkBlockCursor && cursorRow === r;

      // Batch contiguous same-style printable ASCII runs on this row.
      let runText = "";
      let runStartX = 0;
      let runFont = "";
      let runColor = "";
      let runNextCol = -1;

      const flushAsciiRun = () => {
        if (!runText) return;
        if (lastFont !== runFont) {
          ctx.font = runFont;
          lastFont = runFont;
        }
        if (supportsLetterSpacing) {
          const ls = this.getLetterSpacing(ctx, runFont, cw);
          if (lastLetterSpacing !== ls) {
            (ctx as CanvasRenderingContext2D & { letterSpacing: string }).letterSpacing = ls;
            lastLetterSpacing = ls;
          }
        }
        if (lastFillStyle !== runColor) {
          ctx.fillStyle = runColor;
          lastFillStyle = runColor;
        }
        ctx.fillText(runText, runStartX, y + baselineYOffset);
        runText = "";
        runNextCol = -1;
      };

      for (let c = 0; c < colCount; c++) {
        const cell = row.cells[c];
        const style = cell.style;
        const attrs = style.attrs;
        const isBlockCursor = isCursorRow && cursorCol === c;
        const isSelected = sel !== null && c >= sel.startCol && c <= sel.endCol;

        // Fast-path: completely empty default cell with no selection/match/cursor/underline.
        if (
          cell.contentKind === CellContentKind.Empty &&
          style.bg.kind === "default" &&
          attrs === 0 &&
          !isSelected &&
          !matches &&
          !isBlockCursor &&
          !reverseScreen &&
          (frame.hoveredHyperlinkId === 0 || style.hyperlinkId !== frame.hoveredHyperlinkId)
        ) {
          continue;
        }

        const x = c * cw;
        let fg: RGBTuple;
        let bg: RGBTuple;
        let fgAlpha = 1;
        let underlineTuple: RGBTuple;

        if (
          style.fg.kind === "default" &&
          style.bg.kind === "default" &&
          (attrs & (CellAttr.Inverse | CellAttr.Invisible | CellAttr.Faint)) === 0
        ) {
          fg = defaultFgTuple;
          bg = defaultBgTuple;
          underlineTuple =
            style.underlineColor.kind === "default"
              ? fg
              : pal.resolveColor(style.underlineColor, fg);
        } else {
          const resolved = pal.resolveCell(style, frame.modes);
          fg = resolved.fg;
          bg = resolved.bg;
          fgAlpha = resolved.fgAlpha;
          underlineTuple = resolved.underline;
        }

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
          flushAsciiRun();
          const bgCss = cssColorCached(this.colorCssCache, bg, 1);
          if (lastFillStyle !== bgCss) {
            ctx.fillStyle = bgCss;
            lastFillStyle = bgCss;
          }
          ctx.fillRect(x, y, cw, ch);
        }

        const isHoveredLink =
          frame.hoveredHyperlinkId !== 0 && style.hyperlinkId === frame.hoveredHyperlinkId;
        const span = cell.width === CellWidth.Wide ? 2 : 1;
        const cellW = span * cw;

        if (
          cell.width !== CellWidth.SpacerTail &&
          cell.width !== CellWidth.SpacerHead &&
          cell.contentKind !== CellContentKind.Empty &&
          fgAlpha > 0 &&
          ((attrs & CellAttr.Blink) === 0 || frame.blinkVisible)
        ) {
          const bold = (attrs & CellAttr.Bold) !== 0;
          const italic = (attrs & CellAttr.Italic) !== 0;
          const targetFont = bold
            ? italic
              ? boldItalicFont
              : boldFont
            : italic
              ? italicFont
              : normalFont;
          const fgCss = cssColorCached(this.colorCssCache, fg, fgAlpha);

          if (
            cell.contentKind === CellContentKind.ASCII &&
            cell.width === CellWidth.Normal &&
            cell.charCode >= 32 &&
            cell.charCode <= 126
          ) {
            const chStr = String.fromCharCode(cell.charCode);
            if (
              runText &&
              runNextCol === c &&
              runFont === targetFont &&
              runColor === fgCss
            ) {
              runText += chStr;
              runNextCol = c + 1;
            } else {
              flushAsciiRun();
              runText = chStr;
              runStartX = x;
              runFont = targetFont;
              runColor = fgCss;
              runNextCol = c + 1;
            }
          } else {
            flushAsciiRun();
            const text = cellText(cell);
            if (text) {
              ctx.save();
              ctx.beginPath();
              ctx.rect(x, y, cellW, ch);
              ctx.clip();
              if (supportsLetterSpacing && lastLetterSpacing !== "0px") {
                (ctx as CanvasRenderingContext2D & { letterSpacing: string }).letterSpacing = "0px";
              }
              if (lastFont !== targetFont) {
                ctx.font = targetFont;
              }
              ctx.fillStyle = fgCss;
              ctx.fillText(text, x, y + baselineYOffset);
              ctx.restore();
              lastFont = "";
              lastFillStyle = "";
              lastLetterSpacing = "";
            }
          }
        }

        if (
          cell.width !== CellWidth.SpacerTail &&
          cell.width !== CellWidth.SpacerHead
        ) {
          if ((attrs & UL_MASK) !== 0 || isHoveredLink) {
            flushAsciiRun();
            drawUnderline(
              ctx,
              attrs,
              cssColorCached(this.colorCssCache, underlineTuple, 1),
              x,
              y,
              cellW,
              ch,
              metrics.baselinePx,
              metrics.dpr,
              isHoveredLink,
            );
            lastFillStyle = "";
          }
          if ((attrs & CellAttr.Strikethrough) !== 0) {
            flushAsciiRun();
            const strikeCss = cssColorCached(this.colorCssCache, fg, fgAlpha || 1);
            if (lastFillStyle !== strikeCss) {
              ctx.fillStyle = strikeCss;
              lastFillStyle = strikeCss;
            }
            ctx.fillRect(x, Math.round(y + ch * 0.52), cellW, Math.max(1, Math.round(metrics.dpr)));
          }
          if ((attrs & CellAttr.Overline) !== 0) {
            flushAsciiRun();
            const overCss = cssColorCached(this.colorCssCache, fg, fgAlpha || 1);
            if (lastFillStyle !== overCss) {
              ctx.fillStyle = overCss;
              lastFillStyle = overCss;
            }
            ctx.fillRect(x, y, cellW, Math.max(1, Math.round(metrics.dpr)));
          }
        }
      }
      flushAsciiRun();
    }

    if (supportsLetterSpacing && lastLetterSpacing !== "0px") {
      (ctx as CanvasRenderingContext2D & { letterSpacing: string }).letterSpacing = "0px";
    }

    // Non-block cursor (or hollow block when unfocused)
    if (
      frame.cursorVisibleNow &&
      cursorRow < frame.rows &&
      cursorCol < frame.cols &&
      !(frame.focused && frame.cursor.shape === "block")
    ) {
      drawCursor(
        ctx,
        frame.cursor.shape,
        frame.focused,
        cursorCol * cw,
        cursorRow * ch,
        cw,
        ch,
        metrics.dpr,
        pal,
      );
    }

    return true;
  }

  dispose(): void {
    this.colorCssCache.clear();
    this.letterSpacingCache.clear();
  }
}
