#!/usr/bin/env bash
# Build desktop-shell packages: DMGs (mac), NSIS installer (win), or
# AppImage + deb (linux). Target comes from the optional argument
# (mac|win|linux) and defaults to the host platform.
#
# Version comes from the latest git tag (fallback 0.0.0-dev) and is injected
# via electron-builder --config.extraMetadata.version so the packaged
# package.json → app.getVersion() → runkitShell.version all agree. There is
# deliberately NO VERSION file in this repo.
set -euo pipefail

cd "$(dirname "$0")/../app/desktop"

if [ "$#" -gt 1 ]; then
  echo "usage: build-desktop.sh [mac|win|linux]  (default: host platform)" >&2
  exit 1
fi

TARGET="${1:-}"
if [ -z "$TARGET" ]; then
  case "$(uname -s)" in
    Darwin) TARGET=mac ;;
    Linux) TARGET=linux ;;
    MINGW* | MSYS* | CYGWIN*) TARGET=win ;;
    *)
      echo "error: unsupported host platform '$(uname -s)' — pass an explicit target (mac|win|linux)" >&2
      exit 1
      ;;
  esac
fi

case "$TARGET" in
  mac) PLATFORM_FLAG=--mac ;;
  win) PLATFORM_FLAG=--win ;;
  linux) PLATFORM_FLAG=--linux ;;
  *)
    echo "usage: build-desktop.sh [mac|win|linux]  (default: host platform)" >&2
    exit 1
    ;;
esac

VERSION="$(git describe --tags --abbrev=0 2>/dev/null || true)"
VERSION="${VERSION#v}"
[ -n "$VERSION" ] || VERSION="0.0.0-dev"

CHANNEL="${HEXOKIT_CHANNEL:-stable}"
case "$CHANNEL" in
  stable)
    ICON_PATH="build/icon.png"
    BUILDER_CONFIG_ARGS=()
    BUILDER_META_ARGS=(--config.extraMetadata.version="$VERSION")
    ;;
  grid)
    ICON_PATH="build-grid/icon.png"
    BUILDER_CONFIG_ARGS=(--config electron-builder.grid.yml)
    BUILDER_META_ARGS=(--config.extraMetadata.version="$VERSION" --config.extraMetadata.name=hexokit-grid-desktop --config.extraMetadata.hexokitChannel=grid)
    ;;
  *)
    echo "error: invalid HEXOKIT_CHANNEL='$CHANNEL' (want 'stable' or 'grid')" >&2
    exit 1
    ;;
esac

if [ ! -f "$ICON_PATH" ]; then
  echo "error: app/desktop/$ICON_PATH missing — run 'just icons' first" >&2
  exit 1
fi

pnpm install --frozen-lockfile
pnpm run compile
pnpm exec electron-builder "${BUILDER_CONFIG_ARGS[@]}" "$PLATFORM_FLAG" --publish never "${BUILDER_META_ARGS[@]}"

echo "Built $TARGET packages (version $VERSION, channel $CHANNEL) in app/desktop/release/"
