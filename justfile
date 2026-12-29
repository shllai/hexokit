# HexoKit task runner
# Usage: just <recipe>    List all: just --list

# This is automatically done by direnv
set dotenv-load := false

# ─── Doctor ──────────────────────────────────────────────────

# Check that all required tools and dependencies are installed
doctor:
    scripts/doctor.sh

# ─── Setup & Development ──────────────────────────────────────────────

# Ensure tmux.conf exists for Go embed (canonical source: configs/tmux/default.conf)
_ensure-tmux-conf:
    cp configs/tmux/default.conf app/backend/build/tmux.conf

# Copy default config files for local development
setup: _ensure-tmux-conf
    scripts/ensure-pinned-tmux.sh >/dev/null
    scripts/ensure-pinned-hexomux.sh >/dev/null
    cd app/frontend && pnpm install
    cd app/code-bridge && pnpm install
    [ -f .env.local ] || cp .env .env.local
    cd app/frontend && pnpm exec playwright install --with-deps chromium

# Start Go backend (live-reload) + Vite dev server concurrently (just dev --port 4000)
# Backend runs at Frontend port + 1; code-server (when installed) at Frontend
# port + 2 with RK_CODE_SERVER_PORT exported — enables the `code` lens.
# Default: the worktree's derived e2e port (scripts/e2e-env.sh)
dev *args:
    scripts/dev.sh {{args}}

# Run any xk CLI command from source (just dev-xk serve -d)
# Port default comes from ports.env (the one source of truth).
dev-xk *args:
    . app/backend/internal/portpolicy/ports.env && cd app/backend && RK_PORT=$(( ${RK_PORT:-$PORTPOLICY_DAEMON_DEFAULT} + 1 )) go run ./cmd/xk {{args}}

# Start only the Go backend with live-reload (port RK_PORT+1, default 6124)
dev-backend:
    . app/backend/internal/portpolicy/ports.env && cd app/backend && LOG_LEVEL=debug RK_PORT=$(( ${RK_PORT:-$PORTPOLICY_DAEMON_DEFAULT} + 1 )) air

# Start only the Vite dev server (port RK_PORT, default 6123)
dev-frontend:
    . app/backend/internal/portpolicy/ports.env && cd app/frontend && pnpm dev --port "${RK_PORT:-$PORTPOLICY_DAEMON_DEFAULT}"

# ─── Prod & Daemon mode ────────────────────────────────────────────────────

# Build Go binary + frontend for production (embedded assets + ldflags)
build:
    scripts/build.sh

# Bump version, tag, and push a stable release from `main` (CI handles the rest)
release bump="patch":
    scripts/release.sh {{bump}}

# Create and push a Grid canary prerelease tag from `grid` (auto-bumps vX.Y.Z-grid.N)
release-grid *args:
    scripts/release-grid.sh {{args}}

# Serve the What's new posts, drafts and templates for local review
whats-new-preview:
    scripts/whats-new-preview.sh

# Build and run production binary
prod:
    just build
    ./dist/hexokit

# Start HexoKit daemon in background tmux session
up:
    just build
    ./dist/hexokit serve -d

# Stop HexoKit daemon
down:
    ./dist/hexokit serve --stop

# Restart HexoKit daemon
restart:
    just build
    ./dist/hexokit serve --restart

# ─── Desktop shell ───────────────────────────────────────────

# Compile + launch the Electron desktop shell (RK_DESKTOP_URL=http://… loads a URL directly)
dev-desktop:
    scripts/dev-desktop.sh

# Build desktop packages into app/desktop/release/ (just build-desktop [mac|win|linux], default: host platform)
build-desktop *args:
    scripts/build-desktop.sh {{args}}

# ─── Test ────────────────────────────────────────────────────

# Check runner deadlines, process cleanup and suite partitioning
test-feedback:
    node scripts/run-check.mjs node --test scripts/run-check.test.mjs

# Run all tests with phase banners + per-run log
test:
    @scripts/test-all.sh

# Run the release reminder and latest-release-tag checks
test-release:
    node scripts/run-check.mjs scripts/test-release-suite.sh

# Run the pinned shllai/tmux fetcher verification tests
test-pinned-tmux:
    node scripts/run-check.mjs scripts/test-ensure-pinned-tmux.sh

# Test CLI evidence generation on a throwaway rig
test-demo:
    node scripts/run-check.mjs scripts/test-demo.sh

# Run Go tests
[positional-arguments]
test-backend *args: _ensure-tmux-conf
    node scripts/run-check.mjs scripts/test-backend.sh "$@"

# Run the whole Go suite under the race detector (CI's backend test step)
[positional-arguments]
test-backend-race *args: _ensure-tmux-conf
    node scripts/run-check.mjs scripts/test-backend-race.sh "$@"

# Run Vitest unit tests
[positional-arguments]
test-frontend *args:
    node scripts/run-check.mjs --shards=2 pnpm --dir app/frontend test -- "$@"

# Run unified terminal-stack benchmarks and emit a PR-body Markdown table (JSON saved in .bench/)
[positional-arguments]
bench-terminal *args:
    node scripts/run-check.mjs scripts/bench-terminal.sh "$@"

# Run Playwright e2e tests on this worktree's derived port triple (rig block
# 21000–21299, app/backend/internal/portpolicy/ports.env; see
# scripts/e2e-env.sh) with an isolated per-worktree tmux server,
# serialized per worktree by a flock (a second run in the same worktree waits)
[positional-arguments]
test-e2e *args:
    node scripts/run-check.mjs --shards=20 scripts/test-e2e.sh -- "$@"

# Compile the desktop shell and run its Node unit tests
test-desktop-unit:
    node scripts/run-check.mjs scripts/compile-desktop.sh app/desktop test

# Run the desktop shell's Playwright Electron e2e lane against this worktree's derived rig (xvfb-run when headless)
[positional-arguments]
test-desktop-e2e *args:
    node scripts/run-check.mjs --shards=3 scripts/test-desktop-e2e.sh -- "$@"

# Run ad-hoc Playwright commands (just pw test, just pw test mobile-layout, just pw test --ui)
# Targets this worktree's derived rig — the same identity `just dev` and
# `just test-e2e` use here, so the externally-managed dev server is found
# deterministically. RK_E2E_PORT / E2E_TMUX_SERVER override.
[positional-arguments]
pw *args:
    node scripts/run-check.mjs scripts/pw.sh "$@"

# Produce PR evidence in .demo/ using a CLI command list (app/backend/tests/demo/<name>.demo),
# a web spec (app/frontend/tests/demo/<name>.demo.ts), or a shell spec (app/desktop/tests/demo/<name>.demo.ts).
# A name with multiple inputs runs each matching lane.
demo *args:
    scripts/demo.sh {{args}}

# Idle-CPU probe against a LIVE daemon (just perf-idle-cpu /runKit 30, just perf-idle-cpu /runKit/@99 --reduced-motion)
# Loads one HexoKit route, idles N seconds, prints per-process CPU %, renderer
# main-thread breakdown, running animations, per-socket msg/s + kB/s by event
# type, and the top JS self-time entries. Base URL from `xk url` (--url
# overrides). Not a test — it asserts nothing; one instance at a time.
perf-idle-cpu *args:
    scripts/perf-idle-cpu.sh {{args}}

# ─── Assets ──────────────────────────────────────────────────

# Generate icon variants from canonical icon.svg
icons:
    scripts/generate-icons.sh

# ─── Quality ─────────────────────────────────────────────────

# Lint the Go backend (golangci-lint, pinned in scripts/lint.sh)
lint: _ensure-tmux-conf
    scripts/lint.sh

# Type-check frontend without emitting
check:
    cd app/frontend && pnpm exec tsc --noEmit

# Full verification: type-check, test, build
verify: check test build
