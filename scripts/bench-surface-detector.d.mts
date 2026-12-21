export interface SurfaceTileRect {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface SurfaceTileObservation {
  tile_index: number;
  leaf_id: string;
  window_id: string;
  expected_marker: string;
  visible: boolean;
  rect: SurfaceTileRect | null;
  buffer_text: string;
  is_focused?: boolean;
  is_flooding?: boolean;
  expected_updates?: number;
  observed_updates?: number;
  missing_markers?: number;
  expected_keys?: number;
  observed_keys?: number;
  completed_redraw?: boolean;
}

export interface SurfaceFailure {
  kind: "stalled" | "blank" | "hidden" | "overlap" | "misrouted";
  tile_index: number;
  leaf_id: string;
  window_id: string;
  detail: string;
}

export interface SurfaceHealthResult {
  valid: boolean;
  failures: SurfaceFailure[];
}

export function evaluateSurfaceHealth(input?: {
  viewport?: { width: number; height: number };
  tiles?: SurfaceTileObservation[];
}): SurfaceHealthResult;

export function buildCanonicalSurfaceLayout(borrowedWindowIds: string[]): string;
