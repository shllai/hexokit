import { DEFAULT_DARK_THEME, type ThemePalette } from "@/themes";
import { CellAttr, TerminalMode, type CellStyle, type Color } from "../types";

export interface RGBTuple {
  readonly r: number;
  readonly g: number;
  readonly b: number;
}

export interface ResolvedCellColors {
  fg: RGBTuple;
  bg: RGBTuple;
  underline: RGBTuple;
  fgAlpha: number;
}

export function parseHexColor(hex: string): RGBTuple {
  const clean = hex.startsWith("#") ? hex.slice(1) : hex;
  if (clean.length === 3) {
    const r = parseInt(clean[0] + clean[0], 16);
    const g = parseInt(clean[1] + clean[1], 16);
    const b = parseInt(clean[2] + clean[2], 16);
    return { r: Number.isFinite(r) ? r : 0, g: Number.isFinite(g) ? g : 0, b: Number.isFinite(b) ? b : 0 };
  }
  const r = parseInt(clean.slice(0, 2), 16);
  const g = parseInt(clean.slice(2, 4), 16);
  const b = parseInt(clean.slice(4, 6), 16);
  return {
    r: Number.isFinite(r) ? r : 0,
    g: Number.isFinite(g) ? g : 0,
    b: Number.isFinite(b) ? b : 0,
  };
}

export function rgbToCss(c: RGBTuple, alpha = 1): string {
  if (alpha >= 0.999) {
    return `rgb(${c.r},${c.g},${c.b})`;
  }
  return `rgba(${c.r},${c.g},${c.b},${alpha.toFixed(3)})`;
}

export function blendRgb(fg: RGBTuple, bg: RGBTuple, ratio: number): RGBTuple {
  return {
    r: Math.round(fg.r * ratio + bg.r * (1 - ratio)),
    g: Math.round(fg.g * ratio + bg.g * (1 - ratio)),
    b: Math.round(fg.b * ratio + bg.b * (1 - ratio)),
  };
}

const CUBE_STEPS = [0, 95, 135, 175, 215, 255] as const;

export function buildXterm256Table(ansi: readonly string[]): readonly RGBTuple[] {
  const table: RGBTuple[] = new Array<RGBTuple>(256);
  for (let i = 0; i < 16; i++) {
    table[i] = parseHexColor(ansi[i] ?? "#ffffff");
  }
  for (let i = 16; i < 232; i++) {
    const n = i - 16;
    const r = CUBE_STEPS[Math.floor(n / 36)];
    const g = CUBE_STEPS[Math.floor((n % 36) / 6)];
    const b = CUBE_STEPS[n % 6];
    table[i] = { r, g, b };
  }
  for (let i = 232; i < 256; i++) {
    const v = 8 + 10 * (i - 232);
    table[i] = { r: v, g: v, b: v };
  }
  return table;
}

export class ResolvedPalette {
  readonly source: ThemePalette;
  readonly foreground: RGBTuple;
  readonly background: RGBTuple;
  readonly cursorColor: RGBTuple;
  readonly cursorText: RGBTuple;
  readonly selectionBackground: RGBTuple;
  readonly selectionForeground: RGBTuple;
  readonly matchHighlight: RGBTuple;
  readonly activeMatchHighlight: RGBTuple;
  readonly ansi256: readonly RGBTuple[];

  constructor(palette: ThemePalette = DEFAULT_DARK_THEME.palette) {
    this.source = palette;
    this.foreground = parseHexColor(palette.foreground);
    this.background = parseHexColor(palette.background);
    this.cursorColor = parseHexColor(palette.cursorColor);
    this.cursorText = parseHexColor(palette.cursorText);
    this.selectionBackground = parseHexColor(palette.selectionBackground);
    this.selectionForeground = parseHexColor(palette.selectionForeground);
    this.ansi256 = buildXterm256Table(palette.ansi);
    this.matchHighlight = this.ansi256[3];
    this.activeMatchHighlight = this.ansi256[2];
  }

  resolveColor(color: Color, defaultColor: RGBTuple): RGBTuple {
    switch (color.kind) {
      case "default":
        return defaultColor;
      case "indexed":
        return this.ansi256[color.index & 0xff];
      case "rgb":
        return { r: color.r, g: color.g, b: color.b };
    }
  }

  resolveCell(style: CellStyle, modes: number): ResolvedCellColors {
    const reverseScreen = (modes & TerminalMode.ReverseVideo) !== 0;
    const defaultFg = reverseScreen ? this.background : this.foreground;
    const defaultBg = reverseScreen ? this.foreground : this.background;

    let fg = this.resolveColor(style.fg, defaultFg);
    let bg = this.resolveColor(style.bg, defaultBg);

    if ((style.attrs & CellAttr.Inverse) !== 0) {
      const tmp = fg;
      fg = bg;
      bg = tmp;
    }

    const underline =
      style.underlineColor.kind === "default"
        ? fg
        : this.resolveColor(style.underlineColor, fg);

    let fgAlpha = 1;
    if ((style.attrs & CellAttr.Invisible) !== 0) {
      fgAlpha = 0;
    } else if ((style.attrs & CellAttr.Faint) !== 0) {
      fgAlpha = 0.55;
    }

    return { fg, bg, underline, fgAlpha };
  }
}
