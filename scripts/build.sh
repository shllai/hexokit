#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"

echo "==> Copying tmux config to backend embed directory..."
cp "$REPO_ROOT/configs/tmux/default.conf" "$REPO_ROOT/app/backend/build/tmux.conf"

echo "==> Building frontend..."
cd "$REPO_ROOT/app/frontend"
pnpm build

echo "==> Copying frontend dist to backend embed directory..."
rm -rf "$REPO_ROOT/app/backend/build/frontend"
cp -r "$REPO_ROOT/app/frontend/dist" "$REPO_ROOT/app/backend/build/frontend"
# Restore .gitkeep so the embed directory stays tracked in git
touch "$REPO_ROOT/app/backend/build/frontend/.gitkeep"

# Version comes from the latest git tag (fallback 0.0.0-dev), mirroring
# build-desktop.sh — there is deliberately NO VERSION file in this repo
# (tag-driven release flow, ea750837).
VERSION="$(git describe --tags --abbrev=0 2>/dev/null || true)"
VERSION="${VERSION#v}"
[ -n "$VERSION" ] || VERSION="0.0.0-dev"

echo "==> Building code bridge extension (v${VERSION})..."
cd "$REPO_ROOT/app/code-bridge"
pnpm install --frozen-lockfile
pnpm run build
pnpm run package -- "${VERSION}"

echo "==> Copying code bridge VSIX to backend embed directory..."
cp "rk-code-bridge-${VERSION}.vsix" "$REPO_ROOT/app/backend/build/codebridge/rk-code-bridge.vsix"
echo "${VERSION}" > "$REPO_ROOT/app/backend/build/codebridge/VERSION"

CHANNEL="${HEXOKIT_CHANNEL:-stable}"
case "$CHANNEL" in
  stable)
    BINARY_NAME="hexokit"
    LDFLAGS="-X main.version=${VERSION}"
    ;;
  grid)
    BINARY_NAME="hexokit-grid"
    LDFLAGS="-X main.version=${VERSION} -X hexokit/internal/buildid.rawChannel=grid"
    ;;
  *)
    echo "error: invalid HEXOKIT_CHANNEL='$CHANNEL' (want 'stable' or 'grid')" >&2
    exit 1
    ;;
esac

echo "==> Building ${BINARY_NAME} v${VERSION} (channel=${CHANNEL})..."

cd "$REPO_ROOT/app/backend"
mkdir -p "$REPO_ROOT/dist"
CGO_ENABLED=0 go build -ldflags "$LDFLAGS" -o "$REPO_ROOT/dist/${BINARY_NAME}" ./cmd/xk
if [ "$CHANNEL" = "grid" ]; then
  ln -sf "$BINARY_NAME" "$REPO_ROOT/dist/xk-grid"
fi

echo "==> Built dist/${BINARY_NAME} (v${VERSION})"
