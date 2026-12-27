import { describe, expect, it } from "vitest";
import { DEFAULT_DARK_THEME, DEFAULT_LIGHT_THEME } from "@/themes";
import { CellAttr, DEFAULT_COLOR, TerminalMode, type CellStyle } from "../types";
import { ResolvedPalette } from "./palette";

describe("ResolvedPalette", () => {
  it("resolves default, ANSI 0-15, xterm 16-231 cube, 232-255 grayscale, and 24-bit RGB colors", () => {
    const pal = new ResolvedPalette(DEFAULT_DARK_THEME.palette);

    expect(pal.resolveColor(DEFAULT_COLOR, pal.foreground)).toEqual(pal.foreground);
    expect(pal.resolveColor({ kind: "indexed", index: 1 }, pal.foreground)).toEqual(pal.ansi256[1]);
    // Color 196 = pure bright red in 6x6x6 cube (16 + 36*5 + 0 + 0)
    expect(pal.resolveColor({ kind: "indexed", index: 196 }, pal.foreground)).toEqual({
      r: 255,
      g: 0,
      b: 0,
    });
    // Color 232 = darkest grayscale step (8, 8, 8)
    expect(pal.resolveColor({ kind: "indexed", index: 232 }, pal.foreground)).toEqual({
      r: 8,
      g: 8,
      b: 8,
    });
    expect(pal.resolveColor({ kind: "rgb", r: 12, g: 34, b: 56 }, pal.foreground)).toEqual({
      r: 12,
      g: 34,
      b: 56,
    });
  });

  it("handles Inverse, ReverseVideo, Faint, Invisible, and independent underlineColor", () => {
    const pal = new ResolvedPalette(DEFAULT_LIGHT_THEME.palette);
    const baseStyle: CellStyle = {
      fg: DEFAULT_COLOR,
      bg: DEFAULT_COLOR,
      underlineColor: { kind: "rgb", r: 200, g: 10, b: 20 },
      attrs: CellAttr.Inverse | CellAttr.Faint | CellAttr.UnderlineCurly,
      hyperlinkId: 0,
    };

    const resolved = pal.resolveCell(baseStyle, 0);
    expect(resolved.fg).toEqual(pal.background);
    expect(resolved.bg).toEqual(pal.foreground);
    expect(resolved.underline).toEqual({ r: 200, g: 10, b: 20 });
    expect(resolved.fgAlpha).toBeCloseTo(0.55);

    const rev = pal.resolveCell(
      { ...baseStyle, attrs: CellAttr.Invisible },
      TerminalMode.ReverseVideo,
    );
    expect(rev.fg).toEqual(pal.background);
    expect(rev.bg).toEqual(pal.foreground);
    expect(rev.fgAlpha).toBe(0);
  });
});
