import type { CursorState, GridRow } from "../types";
import type { GlyphAtlas } from "./glyph-atlas";
import type { ResolvedPalette } from "./palette";

export type RendererBackendKind = "webgpu" | "webgl2" | "canvas2d";
export type PreferredBackend = "auto" | RendererBackendKind;

export interface SelectionSpan {
  startCol: number;
  endCol: number;
}

export interface SearchMatchSpan {
  startCol: number;
  endCol: number;
  isActive: boolean;
}

export interface PaneRenderFrame {
  canvas: HTMLCanvasElement;
  cols: number;
  rows: number;
  modes: number;
  cursor: CursorState;
  cursorVisibleNow: boolean;
  focused: boolean;
  blinkVisible: boolean;
  rowsData: readonly GridRow[];
  palette: ResolvedPalette;
  hoveredHyperlinkId: number;
  getSelectionForRow?: (viewportRow: number) => SelectionSpan | null;
  getMatchesForRow?: (viewportRow: number) => readonly SearchMatchSpan[];
}

export interface RendererBackend {
  readonly kind: RendererBackendKind;
  renderPane(frame: PaneRenderFrame, atlas: GlyphAtlas): boolean;
  dispose(): void;
}
