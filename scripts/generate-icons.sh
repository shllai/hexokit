#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"

SVG="$REPO_ROOT/app/frontend/public/icon.svg"
GRID_SVG="$REPO_ROOT/app/frontend/public/icon-grid.svg"
OUT="$REPO_ROOT/app/frontend/public/generated-icons"

for f in "$SVG" "$GRID_SVG"; do
  if [ ! -f "$f" ]; then
    echo "Error: $f not found" >&2
    exit 1
  fi
done

mkdir -p "$OUT"
mkdir -p "$REPO_ROOT/app/desktop/build"
mkdir -p "$REPO_ROOT/app/desktop/build-grid"

# Copy favicons (plain file copy, not symlink)
cp "$SVG" "$OUT/favicon.svg"
cp "$GRID_SVG" "$OUT/favicon-grid.svg"

# Generate PNGs with dark background and padding
# Run from app/frontend/ so Node resolves sharp from its node_modules
cd "$REPO_ROOT/app/frontend"
export REPO_ROOT
node --input-type=module <<'SCRIPT'
import sharp from "sharp";
import { readFileSync } from "fs";
import { join } from "path";

const root = process.env.REPO_ROOT;
const out = join(root, "app/frontend/public/generated-icons");
const bg = { r: 15, g: 17, b: 23, alpha: 1 }; // #0f1117

const sets = [
  {
    svg: join(root, "app/frontend/public/icon.svg"),
    desktopOut: join(root, "app/desktop/build/icon.png"),
    desktopLabel: "app/desktop/build/icon.png",
    variants: [
      { name: "icon-192.png",          size: 192, padding: 0.20 },
      { name: "icon-512.png",          size: 512, padding: 0.20 },
      { name: "icon-512-maskable.png", size: 512, padding: 0.40 },
    ],
  },
  {
    svg: join(root, "app/frontend/public/icon-grid.svg"),
    desktopOut: join(root, "app/desktop/build-grid/icon.png"),
    desktopLabel: "app/desktop/build-grid/icon.png",
    variants: [
      { name: "icon-grid-192.png",          size: 192, padding: 0.20 },
      { name: "icon-grid-512.png",          size: 512, padding: 0.20 },
      { name: "icon-grid-512-maskable.png", size: 512, padding: 0.40 },
    ],
  },
];

// Desktop shell icons (1024px) apply a rounded-rect dest-in mask (~22.37%
// corner ratio matching Apple's macOS squircle) so electron-builder converts
// png -> icns cleanly. Committed so desktop builds need neither sharp nor
// the frontend package.
const DESKTOP_SIZE = 1024;
const DESKTOP_PADDING = 0.20;
const DESKTOP_RADIUS = Math.round(DESKTOP_SIZE * 0.2237);
const desktopMask = Buffer.from(
  `<svg width="${DESKTOP_SIZE}" height="${DESKTOP_SIZE}"><rect x="0" y="0" width="${DESKTOP_SIZE}" height="${DESKTOP_SIZE}" rx="${DESKTOP_RADIUS}" ry="${DESKTOP_RADIUS}" fill="#fff"/></svg>`,
);

for (const set of sets) {
  const svgBuf = readFileSync(set.svg);

  for (const { name, size, padding } of set.variants) {
    const innerSize = Math.round(size * (1 - padding));
    const offset = Math.round((size - innerSize) / 2);

    const resized = await sharp(svgBuf)
      .resize(innerSize, innerSize, { fit: "contain", background: { r: 0, g: 0, b: 0, alpha: 0 } })
      .png()
      .toBuffer();

    await sharp({ create: { width: size, height: size, channels: 4, background: bg } })
      .composite([{ input: resized, left: offset, top: offset }])
      .png()
      .toFile(join(out, name));

    console.log(`  ${name} (${size}x${size}, ${Math.round(padding * 100)}% padding)`);
  }

  const innerSize = Math.round(DESKTOP_SIZE * (1 - DESKTOP_PADDING));
  const offset = Math.round((DESKTOP_SIZE - innerSize) / 2);

  const resized = await sharp(svgBuf)
    .resize(innerSize, innerSize, { fit: "contain", background: { r: 0, g: 0, b: 0, alpha: 0 } })
    .png()
    .toBuffer();

  const composed = await sharp({ create: { width: DESKTOP_SIZE, height: DESKTOP_SIZE, channels: 4, background: bg } })
    .composite([{ input: resized, left: offset, top: offset }])
    .png()
    .toBuffer();

  await sharp(composed)
    .composite([{ input: desktopMask, blend: "dest-in" }])
    .png()
    .toFile(set.desktopOut);

  console.log(`  ${set.desktopLabel} (${DESKTOP_SIZE}x${DESKTOP_SIZE}, ${Math.round(DESKTOP_PADDING * 100)}% padding, rounded)`);
}
SCRIPT

echo "Generated icons in $OUT"
