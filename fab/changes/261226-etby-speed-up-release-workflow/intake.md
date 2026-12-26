# Intake: Speed Up Release Workflow and Cancel Superseded Main CI

**Change**: 261226-etby-speed-up-release-workflow
**Created**: 2026-12-26

## Origin

> User ran `just release` and observed two GitHub Actions runs (`Release` on `v4.0.17` and a queued `CI` run on `main` from merging PR #1530 29 seconds earlier), and asked whether both are necessary and how to speed up the `Release` workflow. After reviewing live run timings (`v4.0.15` 13m 12s, `v4.0.16` 8m 43s) and cache diagnostics (`gh cache list`), the user confirmed turning the proposed speedups and `ci.yml` main concurrency tweak into a change ("yes" → "proceed").

## Why

1. **Sequential Go cross-compilation dominates release wall-clock time**: In `.github/workflows/release.yml`, the single `release` job builds all four targets (`darwin/arm64`, `darwin/amd64`, `linux/arm64`, `linux/amd64`) sequentially in a loop on one 4-vCPU runner. Because Go's build cache keys compiled artifacts by `(GOOS, GOARCH, CGO_ENABLED)`, each target compiles cold (~82s each), taking **5m 31s** out of a 6m 45s job (~82% of the job).
2. **Desktop packaging is artificially serialized behind Go compilation**: `desktop-macos`, `desktop-linux`, and `desktop-windows` depend on `needs: release` solely for the `tag`/`version` outputs and for the GitHub Release to exist before `gh release upload`. None of the desktop jobs consume any Go binary or frontend artifact, yet all three wait ~6–7 minutes before even entering runner queues (in `v4.0.15`, `desktop-macos` then waited another 4m 35s in queue, pushing total release duration to 13m 12s).
3. **Broken tag-scoped Go cache wastes time and 10 GB repo cache quota**: `actions/setup-go` in `release.yml` uses its default `cache: true` against `app/backend/go.sum`. In GitHub Actions, caches saved on `refs/tags/v4.0.15` are scoped to that tag ref and cannot be read by `refs/tags/v4.0.16`. Meanwhile `main` has no matching `ubuntu26` `setup-go` cache (`ci.yml` disables `setup-go` cache on `ubuntu-latest` jobs and runs `e2e`/`desktop` on `ubuntu-24.04`). Every release hits `Cache is not found` (0% hit rate), spends ~12s uploading an **848 MB** orphaned cache per tag (`refs/heads/refs/tags/v4.0.14`, `v4.0.15`, `v4.0.16`), and evicts live CI caches from the repo's 10 GB cache budget.
4. **Unstripped binaries and single-threaded gzip inflate build time and download size**: `release.yml` omits `-s -w` from `-ldflags`, shipping full DWARF debug info in every ~48 MB tarball (Go panics keep full file:line stack traces via `.gopclntab` even with `-s -w`), and compresses ~85–100 MB binaries with single-threaded `tar -czf` instead of `pigz`.
5. **Queued `main` CI runs pile up on rapid merges**: `.github/workflows/ci.yml` sets `cancel-in-progress: ${{ github.ref != 'refs/heads/main' }}`, so back-to-back PR merges queue multiple full 19-job CI runs sequentially on `main` instead of cancelling superseded commits.

Because `shllai/hexokit` is a public repository with free concurrent GitHub-hosted standard runners, parallelizing the Go cross-compile matrix and desktop packaging cuts end-to-end release time from **~8m 45s – 13m down to ~2m 30s – 3m 00s** (3–4× faster) while stopping 850 MB/tag cache pollution.

## What Changes

### 1. Parallelize `.github/workflows/release.yml` into `prepare` → parallel `[build-binary × 4, desktop-* × 3]` → `publish`

Restructure `.github/workflows/release.yml` around four job layers while preserving both triggers (`push.tags: ["v*"]` and `workflow_dispatch` with `bump` guarded to `refs/heads/main`) and existing `concurrency` / `permissions: contents: write`:

- **`prepare` job (`runs-on: ubuntu-latest`)**:
  - Guarded by `if: github.event_name == 'push' || github.ref == 'refs/heads/main'`.
  - Exports `outputs.tag` and `outputs.version`.
  - Checks out with `fetch-depth: 0` (the only job needing full tag history) and `ref: ${{ github.event_name == 'workflow_dispatch' && 'main' || github.ref }}`.
  - Runs `Create tag (manual dispatch)` when `github.event_name == 'workflow_dispatch'`.
  - Extracts `tag` and `version` (`id: version`) and computes `base_tag` (`id: release-base`, unchanged minor-release logic).
  - Sets up Node 24 + pnpm, installs & builds `app/frontend`, builds & packages `app/code-bridge` for `${{ steps.version.outputs.version }}`.
  - Stages embedded assets into `embed-assets/` (`embed-assets/frontend/`, `embed-assets/codebridge/rk-code-bridge.vsix`, `embed-assets/codebridge/VERSION`, `embed-assets/tmux.conf`) and uploads via `actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2` (`name: embed-assets`, `include-hidden-files: true`, `retention-days: 1`).
  - Only after frontend and code-bridge builds succeed, creates a **draft** GitHub Release if one does not already exist for `${{ steps.version.outputs.tag }}`:
    - Checks `gh release view "${{ steps.version.outputs.tag }}" --repo "${{ github.repository }}" >/dev/null 2>&1` (`id: release-exists`, `GH_TOKEN: ${{ github.token }}`).
    - When `steps.release-exists.outputs.exists != 'true'`, calls `softprops/action-gh-release@76df9a0d4636bcedaa4271df5a97749b18adabf5 # v3.0.6` with `tag_name: ${{ steps.version.outputs.tag }}`, `draft: true`, `generate_release_notes: true`, `previous_tag: ${{ steps.release-base.outputs.base_tag }}`.

- **`build-binary` matrix job (`needs: prepare`, `runs-on: ubuntu-latest`)**:
  - `strategy: fail-fast: false`, `matrix.include`:
    - `{ os: darwin, arch: arm64 }`
    - `{ os: darwin, arch: amd64 }`
    - `{ os: linux, arch: arm64 }`
    - `{ os: linux, arch: amd64 }`
  - Shallow checkout (`actions/checkout` pinned SHA) at `ref: ${{ needs.prepare.outputs.tag }}` (no `fetch-depth: 0`).
  - `actions/setup-go` (pinned SHA) with `go-version-file: app/backend/go.mod` and **`cache: false`** (eliminating the 0%-hit tag-scoped 848 MB cache upload; cold `go mod download` is ~4s on GitHub's network, faster than restoring a 583 MB `-race` cache).
  - Downloads `embed-assets` into `app/backend/build` via `actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333 # v8.0.2` (preserving `app/backend/build/embed.go` and `.gitkeep` files).
  - Compiles the single target with stripped debug info:
    ```bash
    CGO_ENABLED=0 GOOS="${{ matrix.os }}" GOARCH="${{ matrix.arch }}" \
      go build -ldflags "-s -w -X main.version=${{ needs.prepare.outputs.version }} -X main.telemetryRelease=true" \
      -o "../../dist/${output}/hexokit" ./cmd/xk
    ```
  - Archives using `pigz` when available, falling back to `tar -czf`:
    ```bash
    if command -v pigz >/dev/null 2>&1; then
      tar -I pigz -cf "../../dist/${output}.tar.gz" -C "../../dist/${output}" hexokit
    else
      tar -czf "../../dist/${output}.tar.gz" -C "../../dist/${output}" hexokit
    fi
    ```
  - Uploads `dist/hexokit-${{ matrix.os }}-${{ matrix.arch }}.tar.gz` via `actions/upload-artifact` (`name: binary-${{ matrix.os }}-${{ matrix.arch }}`, `compression-level: 0`, `retention-days: 1`).

- **`publish` job (`needs: [prepare, build-binary]`, `runs-on: ubuntu-latest`)**:
  - Downloads all 4 binary tarballs (`actions/download-artifact` with `pattern: binary-*`, `path: dist`, `merge-multiple: true`).
  - Generates `dist/checksums.txt`: `(cd dist && sha256sum hexokit-*.tar.gz > checksums.txt)` (relative basenames, unchanged contract).
  - Uploads `dist/hexokit-*.tar.gz` and `dist/checksums.txt` via `gh release upload "${{ needs.prepare.outputs.tag }}" dist/hexokit-*.tar.gz dist/checksums.txt --repo "${{ github.repository }}" --clobber` and publishes the draft via `gh release edit "${{ needs.prepare.outputs.tag }}" --repo "${{ github.repository }}" --draft=false` (`GH_TOKEN: ${{ github.token }}`).
  - Depends only on `[prepare, build-binary]` (not desktop jobs) so server binaries still publish even if a platform desktop packaging job fails, matching the documented design decision in `docs/memory/hexokit/build-and-release.md`.

- **Desktop packaging jobs (`desktop-macos`, `desktop-linux`, `desktop-windows`)**:
  - Switch `needs: release` → `needs: prepare` and update `needs.release.outputs.*` → `needs.prepare.outputs.*`.
  - All build, signing/verification (`codesign --verify --deep --strict` on macOS), and `gh release upload ... --clobber` steps stay identical — they now start at `t ≈ 0:30` alongside the 4 Go jobs and upload directly to the draft (or already-published) release.

### 2. Cancel superseded `main` CI runs in `.github/workflows/ci.yml`

Change the concurrency block in `.github/workflows/ci.yml`:

```yaml
concurrency:
  group: ci-${{ github.ref }}
  cancel-in-progress: true
```

Update the comment directly above it to reflect that superseded runs on both PR branches and `main` are cancelled so rapid merges test the latest `main` commit instead of queueing full 19-job CI runs sequentially.

## Affected Memory

- `hexokit/build-and-release`: (modify) Update `§ Release Flow & CI/CD` and `§ Design Decisions` to document the `prepare` → parallel `build-binary` (4-way matrix, `cache: false`, `-s -w`, `pigz`) + `desktop-*` → `publish` (draft-then-publish) workflow topology and job outputs.

## Impact

- `.github/workflows/release.yml` — restructured workflow jobs, pinned `actions/download-artifact@v8.0.2` and `actions/upload-artifact@v7.0.2` SHAs, `-s -w` ldflags, `pigz` compression, `cache: false` on `setup-go`.
- `.github/workflows/ci.yml` — `concurrency.cancel-in-progress: true` for all refs including `main`.
- `docs/memory/hexokit/build-and-release.md` — updated release CI documentation.
- No Go source, frontend source, CLI behavior, release tarball naming, or `checksums.txt` format changes.

## Open Questions

None.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Parallelize the 4 Go cross-compile targets into a 4-way matrix job (`build-binary`) after a `prepare` job that builds frontend + code-bridge once | Discussed — directly eliminates the 5m 31s sequential bottleneck (~82% of release job) on free public-repo runners | S:95 R:95 A:95 D:95 |
| 2 | Certain | Run `desktop-macos`, `desktop-linux`, and `desktop-windows` in parallel with `build-binary` via `needs: prepare` and a draft GitHub Release | Discussed — desktop jobs consume no Go/frontend artifacts and previously waited ~6m idle; `gh release upload` attaches cleanly to draft and published releases | S:90 R:90 A:95 D:90 |
| 3 | Confident | Have `publish` wait only on `[prepare, build-binary]` (not desktop jobs) when flipping `draft: false` | Preserves documented design decision in `docs/memory/hexokit/build-and-release.md` that a desktop packaging failure turns the workflow red after server binaries have published rather than blocking CLI/daemon releases; desktop jobs that finish before `publish` still ship atomically | S:75 R:90 A:85 D:75 |
| 4 | Certain | Disable `setup-go` caching (`cache: false`) in `release.yml` without cross-workflow `go-race-v1` restore | Verified via `gh cache list` and v4.0.15/v4.0.16 logs: tag-scoped caches have 0% hit rate and upload 848 MB dead caches per tag; cold `go mod download` is ~4s vs ~10-15s to unpack a 583 MB `-race` cache | S:95 R:95 A:95 D:90 |
| 5 | Confident | Add `-s -w` to release `go build -ldflags` and use `pigz` with `tar -czf` fallback | Discussed — Go retains `.gopclntab` for full panic stack traces with `-s -w`, shrinks ~48 MB tarballs by ~20%, and `pigz` parallelizes gzip across 4 vCPUs safely with fallback | S:80 R:95 A:90 D:85 |
| 6 | Confident | Set `cancel-in-progress: true` for all refs (including `main`) in `.github/workflows/ci.yml` | Discussed — prevents queued back-to-back 19-job CI runs on `main` during rapid PR merges while still running full CI on tip-of-`main` for cache warming and integration verification | S:80 R:95 A:90 D:80 |
| 7 | Confident | Leave `.github/workflows/pages.yml` unchanged | `pages.yml` runs asynchronously (~50s) after `Release` completes and does not delay binary or desktop release availability; keeping its `workflow_run` trigger avoids risking missed What's New publishes | S:70 R:95 A:85 D:80 |

7 assumptions (3 certain, 4 confident, 0 tentative, 0 unresolved).
