# Plan: Speed Up Release Workflow and Cancel Superseded Main CI

**Change**: 261226-etby-speed-up-release-workflow
**Intake**: `intake.md`

## Requirements

### Build & Release: Parallel Release Pipeline

#### R1: Single `prepare` job for tag resolution, embedded asset build, and draft release creation
`.github/workflows/release.yml` SHALL define a `prepare` job (`runs-on: ubuntu-latest`, guarded by `if: github.event_name == 'push' || github.ref == 'refs/heads/main'`) that resolves or creates the tag, extracts `tag` and `version` as job outputs, determines `base_tag`, builds `app/frontend` and `app/code-bridge`, stages embedded assets (`frontend/`, `codebridge/rk-code-bridge.vsix`, `codebridge/VERSION`, `tmux.conf`) into an uploaded artifact (`embed-assets`, `include-hidden-files: true`, `retention-days: 1`), and creates a draft GitHub Release only if one does not already exist for that tag.

- **GIVEN** a `v*` tag push (e.g., `just release`) or a `workflow_dispatch` on `main`
- **WHEN** `prepare` runs and frontend + code-bridge builds succeed
- **THEN** `prepare` exports `outputs.tag` and `outputs.version`, uploads `embed-assets`, and ensures a draft GitHub Release exists with generated release notes (respecting `previous_tag` on minor bumps)
- **AND** if a release for that tag already exists (e.g., workflow re-run), draft creation is skipped without error
- **AND** if frontend or code-bridge build fails, no empty draft release is created

#### R2: 4-way parallel Go cross-compile matrix with disabled tag cache, stripped binaries, and parallel gzip
`.github/workflows/release.yml` SHALL replace the sequential cross-compile loop with a `build-binary` matrix job (`needs: prepare`, `runs-on: ubuntu-latest`, `strategy.fail-fast: false`) over `darwin/arm64`, `darwin/amd64`, `linux/arm64`, and `linux/amd64`. Each matrix job SHALL perform a shallow checkout at `needs.prepare.outputs.tag`, configure `actions/setup-go` with `cache: false`, download `embed-assets` into `app/backend/build`, compile with `CGO_ENABLED=0` and `-ldflags "-s -w -X main.version=... -X main.telemetryRelease=true"`, archive using `pigz` when present with `tar -czf` fallback, and upload `hexokit-{os}-{arch}.tar.gz` with `compression-level: 0` and `retention-days: 1`.

- **GIVEN** `prepare` has succeeded
- **WHEN** the 4 `build-binary` matrix legs start in parallel
- **THEN** each leg compiles only its target `(GOOS, GOARCH)` with `-s -w` and `main.version`/`main.telemetryRelease=true`, writes zero tag-scoped Go caches, and uploads `hexokit-{os}-{arch}.tar.gz` containing the single `hexokit` binary

#### R3: Publish server binaries and checksums without waiting on desktop packaging
`.github/workflows/release.yml` SHALL define a `publish` job (`needs: [prepare, build-binary]`, `runs-on: ubuntu-latest`) that downloads all four `binary-*` artifacts into `dist/`, generates `dist/checksums.txt` with relative tarball basenames (`(cd dist && sha256sum hexokit-*.tar.gz > checksums.txt)`), uploads `dist/hexokit-*.tar.gz` and `dist/checksums.txt` to the release via `gh release upload --repo "${{ github.repository }}" --clobber`, and publishes the draft via `gh release edit --repo "${{ github.repository }}" --draft=false`.

- **GIVEN** all 4 `build-binary` matrix legs succeed
- **WHEN** `publish` executes
- **THEN** `dist/checksums.txt` and all 4 `hexokit-{os}-{arch}.tar.gz` tarballs are uploaded and the GitHub Release transitions to published (`draft: false`)
- **AND** a failure in any `desktop-*` job does not block server binary publication (matching the documented release contract)

#### R4: Desktop packaging jobs run in parallel with Go cross-compilation
`desktop-macos`, `desktop-linux`, and `desktop-windows` in `.github/workflows/release.yml` SHALL depend on `needs: prepare` instead of `needs: release` and consume `needs.prepare.outputs.tag` and `needs.prepare.outputs.version`, retaining all existing build, macOS `codesign --verify --deep --strict`, and `gh release upload ... --clobber` steps.

- **GIVEN** `prepare` has created the draft release and exported `tag`/`version`
- **WHEN** `build-binary` starts
- **THEN** `desktop-macos`, `desktop-linux`, and `desktop-windows` start immediately in parallel and upload their native packages (`*.dmg`, `*.AppImage`, `*.exe`) directly to the draft (or already-published) release

### CI: Main Branch Concurrency

#### R5: Cancel superseded `main` CI runs
`.github/workflows/ci.yml` SHALL set `concurrency.cancel-in-progress: true` for all refs (including `refs/heads/main`) so rapid PR merges cancel queued/in-progress CI runs for superseded `main` commits instead of piling up sequential 19-job runs.

- **GIVEN** a `CI` run is already in progress on `refs/heads/main`
- **WHEN** another PR merges to `main`
- **THEN** the superseded `main` CI run is cancelled and CI executes on the latest `main` commit

### Non-Goals

- Modifying `.github/workflows/pages.yml` — What's New publishing runs asynchronously after Release completes (~50s) and does not block release availability.
- Changing `scripts/release.sh`, `scripts/build.sh`, release tarball naming (`hexokit-{os}-{arch}.tar.gz`), or `checksums.txt` format.
- Adding cross-workflow Go cache restoration in `release.yml` — restoring a 583 MB `-race` archive from `main` is slower than a ~4s cold `go mod download`.

### Design Decisions

#### Parallel `prepare` → `[build-binary × 4, desktop-* × 3]` → `publish` release pipeline with draft release
**Decision**: Split the single `release` job into `prepare` (tag/version + frontend/code-bridge + draft release), a 4-way parallel `build-binary` matrix (`cache: false`, `-s -w`, `pigz`), parallel `desktop-{macos,linux,windows}` jobs (`needs: prepare`), and a `publish` job (`needs: [prepare, build-binary]`) that uploads Go tarballs + `checksums.txt` and flips `--draft=false`.
**Why**: Sequential Go cross-compilation took 5m 31s (~82% of the old `release` job) and blocked desktop jobs for ~6m even though desktop packaging uses no Go or frontend artifacts. Creating a draft release at the end of `prepare` lets all 7 build jobs run in parallel on free public-repo runners (~2m 30s–3m total vs 8m 45s–13m) while keeping `publish` independent of desktop packaging failures and avoiding a stray empty draft if frontend/code-bridge fails.
**Rejected**: Single runner sequential loop (5m 31s bottleneck); waiting on desktop jobs inside `publish` (a Windows/macOS packaging flake would block server binary publication); restoring `main`'s `go-race-v1` cache in `build-binary` (unpacking 583 MB of unusable `-race` objects is slower than a 4s `go mod download`, while default `setup-go` caching on tags had a 0% hit rate and wrote 848 MB orphaned caches per tag).
*Introduced by*: 261226-etby-speed-up-release-workflow

#### Cancel superseded `main` CI runs
**Decision**: Set `concurrency.cancel-in-progress: true` in `.github/workflows/ci.yml` for all refs including `refs/heads/main`.
**Why**: With `cancel-in-progress: false` on `main`, back-to-back PR merges queued multiple 19-job CI runs sequentially, stalling feedback and tying up runners on superseded commits.
**Rejected**: Dropping `push: branches: [main]` entirely (loses default-branch cache warming and post-merge integration checks on tip-of-`main`).
*Introduced by*: 261226-etby-speed-up-release-workflow

## Tasks

### Phase 1: Workflow Changes

- [x] T001 Restructure `.github/workflows/release.yml` into `prepare` (tag/version + frontend + code-bridge + `embed-assets` artifact + idempotent draft release), 4-way parallel `build-binary` matrix (`cache: false`, `-s -w`, `pigz` with fallback, `compression-level: 0`), parallel `desktop-{macos,linux,windows}` (`needs: prepare`), and `publish` (`needs: [prepare, build-binary]`, `checksums.txt`, `gh release upload`, `gh release edit --draft=false`) <!-- R1, R2, R3, R4 -->
- [x] T002 [P] Update `.github/workflows/ci.yml` concurrency block to `cancel-in-progress: true` with updated rationale comment <!-- R5 -->

### Phase 2: Verification

- [x] T003 Validate `.github/workflows/release.yml` and `.github/workflows/ci.yml` YAML syntax, pinned action SHAs, job/output references, and run `just test-release` <!-- R1, R2, R3, R4, R5 -->

## Acceptance

### Functional Completeness

- [ ] A-001 R1: `.github/workflows/release.yml` defines `prepare` with `outputs.tag` and `outputs.version`, builds frontend and code-bridge, uploads `embed-assets` (including hidden files), and idempotently creates a draft GitHub Release after builds succeed
- [ ] A-002 R2: `build-binary` runs a 4-target matrix (`darwin/arm64`, `darwin/amd64`, `linux/arm64`, `linux/amd64`) with `needs: prepare`, shallow checkout at `needs.prepare.outputs.tag`, `setup-go` `cache: false`, `-ldflags "-s -w -X main.version=... -X main.telemetryRelease=true"`, `pigz` with `tar -czf` fallback, and `compression-level: 0` artifact upload
- [ ] A-003 R3: `publish` depends on `[prepare, build-binary]`, downloads all 4 tarballs, writes `dist/checksums.txt` with relative basenames, uploads tarballs and checksums with `--repo "${{ github.repository }}" --clobber`, and publishes via `gh release edit --draft=false`
- [ ] A-004 R4: `desktop-macos`, `desktop-linux`, and `desktop-windows` depend on `needs: prepare`, reference `needs.prepare.outputs.tag`/`version`, and retain all existing packaging, macOS `codesign --verify --deep --strict`, and upload steps
- [ ] A-005 R5: `.github/workflows/ci.yml` sets `concurrency.cancel-in-progress: true` for all refs including `main`

### Behavioral Correctness

- [ ] A-006 R1: Both `push.tags: ["v*"]` and `workflow_dispatch` (guarded to `refs/heads/main`) paths resolve `tag`, `version`, and `base_tag` identically to the prior workflow, and minor-release notes still set `previous_tag`
- [ ] A-007 R2: `app/backend/build/embed.go` is preserved when `embed-assets` downloads into `app/backend/build` and embeds `frontend/`, `codebridge/rk-code-bridge.vsix`, `codebridge/VERSION`, and `tmux.conf`

### Edge Cases & Error Handling

- [ ] A-008 R1: Re-running a failed release workflow does not fail on duplicate release creation because `prepare` checks `gh release view` before creating the draft release
- [ ] A-009 R2: Missing `pigz` on a runner falls back cleanly to `tar -czf`

### Code Quality

- [ ] A-010 Pattern consistency: All GitHub Actions in `.github/workflows/release.yml` and `.github/workflows/ci.yml` are pinned to full commit SHAs with trailing version comments matching existing workflow style
- [ ] A-011 Validation: Both workflow YAML files parse cleanly and `just test-release` passes

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Pin `actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333 # v8.0.2` and reuse existing `actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2` | Matches full-SHA pinning convention across all `.github/workflows/*.yml`; both verified latest official releases via `gh api` | S:95 R:95 A:100 D:95 |
| 2 | Certain | Pass `--repo "${{ github.repository }}"` to `gh release` calls in `publish` and `prepare` | Allows `publish` to skip `actions/checkout` cleanly (~5s saved) while guaranteeing repo resolution | S:95 R:95 A:100 D:95 |

2 assumptions (2 certain, 0 confident, 0 tentative).
