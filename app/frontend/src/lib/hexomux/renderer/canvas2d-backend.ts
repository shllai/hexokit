import { CellAttr, CellContentKind, CellWidth, type CursorShape } from "../types";
import { cellText, type GlyphAtlas } from "./glyph-atlas";
import { rgbToCss, type RGBTuple, type ResolvedPalette } from "./palette";
import type { PaneRenderFrame, RendererBackend } from "./types-renderer";

function blendRgb(fg: RGBTuple, bg: RGBTuple, ratio: number): RGBTuple {
  return {
    r: Math.round(fg.r * ratio + bg.r * (1 - ratio)),
    g: Math.round(fg.g * ratio + bg.g * (1 - ratio)),
    b: Math.round(fg.b * ratio + bg.b * (1 - ratio)),
  };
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
    const defaultBg = rgbToCss(pal.background);
    ctx.fillStyle = defaultBg;
    ctx.fillRect(0, 0, targetW, targetH);

    const fontPx = cfg.fontSizeCss * metrics.dpr;
    const rowCount = Math.min(frame.rows, frame.rowsData.length);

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
          ctx.fillStyle = rgbToCss(bg);
          ctx.fillRect(x, y, cw, ch);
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
            ctx.save();
            ctx.beginPath();
            ctx.rect(x, y, cellW, ch);
            ctx.clip();
            ctx.font = `${italic ? "italic " : ""}${bold ? "bold " : ""}${fontPx}px ${cfg.fontFamily}`;
            ctx.textBaseline = "alphabetic";
            ctx.textAlign = "left";
            ctx.fillStyle = rgbToCss(fg, fgAlpha);
            ctx.fillText(text, x, y + metrics.baselinePx);
            ctx.restore();
          }
        }

        if (
          cell.width !== CellWidth.SpacerTail &&
          cell.width !== CellWidth.SpacerHead
        ) {
          const ulMask =
            CellAttr.UnderlineSingle |
            CellAttr.UnderlineDouble |
            CellAttr.UnderlineCurly |
            CellAttr.UnderlineDotted |
            CellAttr.UnderlineDashed;
          if ((attrs & ulMask) !== 0 || isHoveredLink) {
            drawUnderline(
              ctx,
              attrs,
              rgbToCss(resolved.underline),
              x,
              y,
              cellW,
              ch,
              metrics.baselinePx,
              metrics.dpr,
              isHoveredLink,
            );
          }
          if ((attrs & CellAttr.Strikethrough) !== 0) {
            ctx.fillStyle = rgbToCss(fg, fgAlpha || 1);
            ctx.fillRect(x, Math.round(y + ch * 0.52), cellW, Math.max(1, Math.round(metrics.dpr)));
          }
          if ((attrs & CellAttr.Overline) !== 0) {
            ctx.fillStyle = rgbToCss(fg, fgAlpha || 1);
            ctx.fillRect(x, y, cellW, Math.max(1, Math.round(metrics.dpr)));
          }
        }
      }
    }

    // Non-block cursor (or hollow block when unfocused)
    if (
      frame.cursorVisibleNow &&
      frame.cursor.row < frame.rows &&
      frame.cursor.col < frame.cols &&
      !(frame.focused && frame.cursor.shape === "block")
    ) {
      drawCursor(
        ctx,
        frame.cursor.shape,
        frame.focused,
        frame.cursor.col * cw,
        frame.cursor.row * ch,
        cw,
        ch,
        metrics.dpr,
        pal,
      );
    }

    return true;
  }

  dispose(): void {
    // Stateless per-pane 2D rendering; nothing to dispose.
  }
}
