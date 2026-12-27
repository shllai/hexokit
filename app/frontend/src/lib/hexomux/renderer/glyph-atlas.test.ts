import { describe, expect, it } from "vitest";
import { CellWidth } from "../types";
import { GlyphAtlas, INITIAL_ATLAS_SIZE, MAX_ATLAS_SIZE, isColorEmojiText } from "./glyph-atlas";

describe("GlyphAtlas", () => {
  it("packs monochrome, bold/italic, wide CJK, and color emoji glyphs with distinct keys", () => {
    const atlas = new GlyphAtlas({ fontSizeCss: 13, dpr: 2 });
    expect(atlas.width).toBe(INITIAL_ATLAS_SIZE);
    expect(atlas.cellMetrics.dpr).toBe(2);
    expect(atlas.cellMetrics.cellWidthPx).toBeGreaterThan(0);

    const a = atlas.getOrRasterize("A", false, false, CellWidth.Normal)!;
    const aBold = atlas.getOrRasterize("A", true, false, CellWidth.Normal)!;
    const wide = atlas.getOrRasterize("中", false, false, CellWidth.Wide)!;
    const emoji = atlas.getOrRasterize("👨‍👩‍👧‍👦", false, false, CellWidth.Wide)!;

    expect(a.isColorGlyph).toBe(false);
    expect(aBold.key).not.toBe(a.key);
    expect(wide.cellSpan).toBe(2);
    expect(wide.width).toBe(atlas.cellMetrics.cellWidthPx * 2);
    expect(emoji.isColorGlyph).toBe(true);
    expect(isColorEmojiText("🚀")).toBe(true);
    expect(isColorEmojiText("A")).toBe(false);

    // Cache hit returns identical entry without increasing entryCount
    const countBefore = atlas.entryCount;
    const aCached = atlas.getOrRasterize("A", false, false, CellWidth.Normal)!;
    expect(aCached).toBe(a);
    expect(atlas.entryCount).toBe(countBefore);
  });

  it("invalidates cache on fontSize or DPR change and grows when shelf overflows", () => {
    const atlas = new GlyphAtlas({ fontSizeCss: 14, dpr: 1 });
    const gen1 = atlas.atlasGeneration;
    atlas.getOrRasterize("X", false, false, CellWidth.Normal);
    expect(atlas.entryCount).toBe(1);

    const changed = atlas.configure({ dpr: 2 });
    expect(changed).toBe(true);
    expect(atlas.atlasGeneration).toBeGreaterThan(gen1);
    expect(atlas.entryCount).toBe(0);

    // No-op configure returns false
    expect(atlas.configure({ dpr: 2 })).toBe(false);

    // Fill past 1024x1024 to trigger growth to MAX_ATLAS_SIZE (2048)
    const wideAtlas = new GlyphAtlas({ fontSizeCss: 48, dpr: 2 });
    for (let i = 0; i < 400; i++) {
      wideAtlas.getOrRasterize(String.fromCodePoint(0x4e00 + i), false, false, CellWidth.Wide);
    }
    expect(wideAtlas.width).toBe(MAX_ATLAS_SIZE);
  });
});
