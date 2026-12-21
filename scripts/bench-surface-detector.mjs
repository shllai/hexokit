/**
 * Surface-health failure detector and canonical split-layout builder for
 * `surfaces` and `surface-echo` live-TTY benchmarks.
 * Zero external dependencies — usable by both Node report tooling and
 * Playwright bench specs.
 */

function escapeRegExp(str) {
  return String(str).replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function containsWholeMarker(bufferText, marker) {
  if (!marker || !bufferText) return false;
  const re = new RegExp(`(?:^|[^A-Za-z0-9_])${escapeRegExp(marker)}(?:[^A-Za-z0-9_]|$)`);
  return re.test(bufferText);
}

/**
 * Evaluate surface health across all visible split-TTY tiles.
 * Flags hidden/zero-area/out-of-viewport tiles, overlapping tile bounds,
 * blank buffers, misrouted foreign markers, and stalled updates/markers.
 */
export function evaluateSurfaceHealth({
  viewport = { width: 1280, height: 800 },
  tiles = [],
} = {}) {
  const failures = [];
  const vpW = Number(viewport?.width ?? 1280);
  const vpH = Number(viewport?.height ?? 800);

  for (const t of tiles) {
    const tileIndex = Number(t.tile_index ?? 0);
    const leafId = String(t.leaf_id ?? "");
    const windowId = String(t.window_id ?? "");
    const rect = t.rect;

    if (!t.visible || !rect || rect.width <= 1 || rect.height <= 1) {
      failures.push({
        kind: "hidden",
        tile_index: tileIndex,
        leaf_id: leafId,
        window_id: windowId,
        detail: !t.visible
          ? "tile is not visible"
          : `zero or invalid rect (${rect ? `${rect.width}x${rect.height}` : "null"})`,
      });
    } else if (
      rect.x < -1 ||
      rect.y < -1 ||
      rect.x + rect.width > vpW + 1 ||
      rect.y + rect.height > vpH + 1
    ) {
      failures.push({
        kind: "hidden",
        tile_index: tileIndex,
        leaf_id: leafId,
        window_id: windowId,
        detail: `tile bounds (${Math.round(rect.x)},${Math.round(rect.y)} ${Math.round(rect.width)}x${Math.round(rect.height)}) exceed viewport ${vpW}x${vpH}`,
      });
    }
  }

  for (let i = 0; i < tiles.length; i++) {
    const a = tiles[i];
    if (!a.visible || !a.rect || a.rect.width <= 1 || a.rect.height <= 1) continue;
    for (let j = i + 1; j < tiles.length; j++) {
      const b = tiles[j];
      if (!b.visible || !b.rect || b.rect.width <= 1 || b.rect.height <= 1) continue;
      const ix = Math.max(
        0,
        Math.min(a.rect.x + a.rect.width, b.rect.x + b.rect.width) - Math.max(a.rect.x, b.rect.x),
      );
      const iy = Math.max(
        0,
        Math.min(a.rect.y + a.rect.height, b.rect.y + b.rect.height) - Math.max(a.rect.y, b.rect.y),
      );
      if (ix > 1 && iy > 1) {
        failures.push({
          kind: "overlap",
          tile_index: Number(b.tile_index ?? j),
          leaf_id: String(b.leaf_id ?? ""),
          window_id: String(b.window_id ?? ""),
          detail: `overlaps tile ${a.leaf_id} by ${Math.round(ix)}x${Math.round(iy)}px`,
        });
      }
    }
  }

  for (const t of tiles) {
    const tileIndex = Number(t.tile_index ?? 0);
    const leafId = String(t.leaf_id ?? "");
    const windowId = String(t.window_id ?? "");
    const buf = String(t.buffer_text ?? "");
    const trimmed = buf.trim();

    if (trimmed.length === 0) {
      failures.push({
        kind: "blank",
        tile_index: tileIndex,
        leaf_id: leafId,
        window_id: windowId,
        detail: "terminal buffer is blank",
      });
      continue;
    }

    let sawMisrouted = false;
    for (const other of tiles) {
      if (other === t || other.tile_index === t.tile_index) continue;
      const foreignMarker = String(other.expected_marker ?? "");
      if (foreignMarker && containsWholeMarker(buf, foreignMarker)) {
        sawMisrouted = true;
        failures.push({
          kind: "misrouted",
          tile_index: tileIndex,
          leaf_id: leafId,
          window_id: windowId,
          detail: `observed foreign marker ${foreignMarker} from tile ${other.tile_index} (${other.window_id})`,
        });
      }
    }

    const expectedMarker = String(t.expected_marker ?? "");
    if (expectedMarker && !containsWholeMarker(buf, expectedMarker) && !sawMisrouted) {
      failures.push({
        kind: "stalled",
        tile_index: tileIndex,
        leaf_id: leafId,
        window_id: windowId,
        detail: `missing expected marker ${expectedMarker}`,
      });
    }

    if (!t.is_focused && !t.is_flooding && typeof t.expected_updates === "number" && t.expected_updates > 0) {
      const obs = Number(t.observed_updates ?? 0);
      const missing = Number(t.missing_markers ?? 0);
      if (obs === 0 || missing > 0) {
        failures.push({
          kind: "stalled",
          tile_index: tileIndex,
          leaf_id: leafId,
          window_id: windowId,
          detail: `neighbor updates stalled: observed ${obs}/${t.expected_updates} (missing=${missing})`,
        });
      }
    }

    if (t.is_focused && typeof t.expected_keys === "number" && t.expected_keys > 0) {
      const obsKeys = Number(t.observed_keys ?? 0);
      if (obsKeys < t.expected_keys) {
        failures.push({
          kind: "stalled",
          tile_index: tileIndex,
          leaf_id: leafId,
          window_id: windowId,
          detail: `focused tile stalled: observed ${obsKeys}/${t.expected_keys} keys`,
        });
      }
    }

    if (t.completed_redraw === false) {
      failures.push({
        kind: "stalled",
        tile_index: tileIndex,
        leaf_id: leafId,
        window_id: windowId,
        detail: "simultaneous redraw completion marker missing",
      });
    }
  }

  return {
    valid: failures.length === 0,
    failures,
  };
}

/**
 * Build the canonical `@rk_win_layout` split-tree string for 1, 4, 9, or 16
 * live TTY surfaces (one home `tty` plus `N - 1` borrowed `@<id>/tty` leaves).
 */
export function buildCanonicalSurfaceLayout(borrowedWindowIds) {
  const leaves = ["tty", ...borrowedWindowIds.map((wid) => `${wid}/tty`)];
  const count = leaves.length;
  if (count === 1) return "tty";
  if (count === 2) return `h(${leaves[0]},${leaves[1]})`;
  const cols = Math.ceil(Math.sqrt(count));
  const rows = [];
  for (let i = 0; i < count; i += cols) {
    const slice = leaves.slice(i, i + cols);
    rows.push(slice.length === 1 ? slice[0] : `h(${slice.join(",")})`);
  }
  return rows.length === 1 ? rows[0] : `v(${rows.join(",")})`;
}
