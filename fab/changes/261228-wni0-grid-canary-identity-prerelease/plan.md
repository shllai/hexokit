# Plan: Add hexokit-grid (xk-grid) Canary Build Identity and Prerelease Pipeline

**Change**: 261228-wni0-grid-canary-identity-prerelease
**Intake**: `intake.md`

## Requirements

### Build Identity: Channel Profile (`internal/buildid`)

#### R1: Closed-Set Build Channel Enum and Link-Time Profile
The backend MUST define a central `app/backend/internal/buildid` package containing a closed-set `Channel` type (`ChannelStable = "stable"`, `ChannelGrid = "grid"`) with `ParseChannel(s string) (Channel, error)`, a link-time variable `rawChannel` (default `"stable"`, overridden via `-X hexokit/internal/buildid.rawChannel=grid`), and a pure `Profile` lookup (`For(ch Channel) Profile` and `Current() Profile`) plus a test-only override seam (`OverrideForTest(ch Channel) func()`). An invalid `rawChannel` MUST fail closed in `init()` (panic). `ChannelStable` MUST preserve every existing HexoKit identifier byte-for-byte.

- **GIVEN** a binary compiled with default ldflags (no `-X hexokit/internal/buildid.rawChannel`)
- **WHEN** `buildid.Current()` is called
- **THEN** it returns `ChannelStable` with `BinaryName: "hexokit"`, `ShortAlias: "xk"`, `HomeName: "hexokit"`, `UseLegacyHomeFallback: true`, `DaemonSocket: "rk-daemon"`, `LaunchdLabel: "ai.shll.hexokit.daemon"`, `SystemdUnitName: "hexokit-daemon.service"`, `TailnetHostnamePrefix: "hk-"`, `DesktopAppBundleName: "HexoKit.app"`, `DesktopBundleID: "ai.shll.run-kit"`, and `IsPrereleaseChannel: false`

- **GIVEN** a binary compiled with `-X hexokit/internal/buildid.rawChannel=grid` (or `buildid.For(buildid.ChannelGrid)`)
- **WHEN** `buildid.Current()` is called
- **THEN** it returns `ChannelGrid` with `BinaryName: "hexokit-grid"`, `ShortAlias: "xk-grid"`, `HomeName: "hexokit-grid"`, `UseLegacyHomeFallback: false`, `DaemonSocket: "rk-grid-daemon"`, `DaemonSession: "rk-grid-daemon"`, `DaemonCacheDir: "rk-grid"`, `LaunchdLabel: "hexokit-grid.daemon"`, `LaunchdStartLabel: "hexokit-grid.daemon-start"`, `SystemdUnitName: "hexokit-grid.daemon.service"`, `TailnetHostnamePrefix: "hk-grid-"`, `TailnetFallbackHost: "hk-grid-host"`, `DesktopProductName: "HexoKit Grid"`, `DesktopAppBundleName: "HexoKit Grid.app"`, `DesktopBundleID: "ai.shll.hexokit.grid"`, `DesktopAssetPrefix: "hexokit-grid-desktop-"`, `DesktopLinuxEntryName: "hexokit-grid-desktop.desktop"`, `DesktopLinuxBinName: "hexokit-grid-desktop"`, `DesktopLinuxIconName: "hexokit-grid-desktop"`, `TarballPrefix: "hexokit-grid-"`, and `IsPrereleaseChannel: true`

#### R2: Prerelease Tag Matching and Semver Ordering
`internal/buildid` MUST provide `MatchesPrereleaseTag(tag string, ch Channel) bool` and `ComparePrereleaseTags(a, b string) int` for `v*-grid.*` tags so CLI update, desktop update, and ambient updatecheck share one canonical tag selector.

- **GIVEN** GitHub release tags `v4.0.0`, `v4.1.0-rc.1`, `v4.1.0-grid.2`, `v4.1.0-grid.10`, and `v4.2.0-grid.1`
- **WHEN** filtered with `MatchesPrereleaseTag(tag, ChannelGrid)` and compared with `ComparePrereleaseTags`
- **THEN** only the `-grid.` tags match, and ordering places `v4.2.0-grid.1 > v4.1.0-grid.10 > v4.1.0-grid.2`

### Configuration & Storage: Isolated `apphome` and Port Policy

#### R3: Isolated `apphome`, State Lock, and Legacy-Migration Suppression
When `channel=grid`, `internal/apphome` MUST resolve `ConfigDir()` to `$HOME/.config/hexokit-grid` and `StateDir()` to `${XDG_STATE_HOME:-$HOME/.local/state}/hexokit-grid` (and all state leaf resolvers under it), MUST NOT fall back to `run-kit`, MUST return `false` from `UnmigratedExistingInstall()`, and MUST lock a channel-scoped target in `LockStateHome` so there is zero lock collision with stable `hexokit`. `internal/homemigrate` (`Migrate`, `MoveRKTenants`, `DeleteLegacyHomes`) and `internal/settings` legacy `~/.rk/settings.yaml` fallback MUST no-op on `channel=grid`. `internal/tmux` managed-conf header/drop-in checks MUST reflect `hexokit-grid` when `!UseLegacyHomeFallback`.

- **GIVEN** `$HOME/.config/run-kit` and `$XDG_STATE_HOME/run-kit` exist on disk and `channel=grid` is active
- **WHEN** `apphome.ConfigDir()`, `apphome.StateDir()`, `apphome.UnmigratedExistingInstall()`, and `homemigrate.Migrate()` are called
- **THEN** `ConfigDir()` returns `$HOME/.config/hexokit-grid`, `StateDir()` returns `$XDG_STATE_HOME/hexokit-grid`, `UnmigratedExistingInstall()` returns `false`, and `homemigrate.Migrate()` does not copy or delete `run-kit`

- **GIVEN** `channel=stable` is active
- **WHEN** `apphome.ConfigDir()` and `apphome.StateDir()` are called with `$HOME/.config/run-kit` present
- **THEN** the existing dual-read `run-kit` fallback and `XDG_CONFIG_HOME`-ignored behavior remain unchanged

#### R4: Canary Default Ports in `portpolicy`, `config`, and `settings`
`app/backend/internal/portpolicy/ports.env` MUST define `PORTPOLICY_DAEMON_GRID_DEFAULT=6133` and `PORTPOLICY_GH_HOOKS_GRID=21901` alongside unchanged stable values (`6123`, `21900`). `internal/portpolicy` MUST expose `DaemonGridDefault`, `GHHooksGrid`, `DaemonDefaultFor(ch)`, `ActiveDaemonDefault()`, `GHHooksFor(ch)`, and `ActiveGHHooks()`. `internal/config.Load()` MUST default to `6133` (and `ResolvedCodeServerPort()` to `6135`) on `channel=grid` without triggering the legacy port-`3000` virtual pin, and `internal/settings`'s `port` registry default metadata MUST reflect `ActiveDaemonDefault()`.

- **GIVEN** `channel=grid` with no `RK_PORT`, no `config.yaml` port, and a legacy `~/.config/run-kit` dir present
- **WHEN** `config.Load()` runs
- **THEN** `cfg.Port` is `6133` and `cfg.ResolvedCodeServerPort()` is `6135`

- **GIVEN** `channel=stable` with no `RK_PORT` and no legacy dir
- **WHEN** `config.Load()` runs
- **THEN** `cfg.Port` is `6123` and `cfg.ResolvedCodeServerPort()` is `6125`

### Daemon, Autostart, Tailscale & CLI Identity

#### R5: Isolated Daemon Socket, Session, Cache Dir, and OS Autostart Labels
`internal/daemon` MUST resolve its active tmux socket (`rk-grid-daemon`), session name (`rk-grid-daemon`), and cache log directory (`rk-grid`) from `buildid.Current()` on `channel=grid` (leaving `rk-daemon` / `rk` on `channel=stable`), and MUST NOT probe `LegacySessionName` (`rk`) on `channel=grid`. `internal/daemon/ghhooks.go` MUST default to `portpolicy.ActiveGHHooks()`. `internal/daemon/autostart` MUST use `hexokit-grid.daemon` (macOS LaunchAgent plist `~/Library/LaunchAgents/hexokit-grid.daemon.plist`), `hexokit-grid.daemon-start` (macOS on-demand launchd job), and `hexokit-grid.daemon.service` (Linux systemd user unit) on `channel=grid`, while keeping `ai.shll.hexokit.daemon`, `ai.shll.hexokit.daemon-start`, and `hexokit-daemon.service` unchanged on `channel=stable`.

- **GIVEN** `channel=grid`
- **WHEN** autostart renders the macOS LaunchAgent and Linux systemd unit
- **THEN** macOS writes `Label` `hexokit-grid.daemon` at `~/Library/LaunchAgents/hexokit-grid.daemon.plist` and Linux writes unit `hexokit-grid.daemon.service` with `Description=HexoKit Grid daemon ...`

- **GIVEN** `channel=stable`
- **WHEN** autostart renders the macOS LaunchAgent and Linux systemd unit
- **THEN** macOS writes `ai.shll.hexokit.daemon` and Linux writes `hexokit-daemon.service` byte-identically to before

#### R6: Isolated Tailscale Hostname Prefix, CLI Root Name, Shell Completion, and `selfpath`
`internal/tailnet`'s `DefaultHostname` and `DefaultHostnameFrom` MUST prefix with `hk-grid-` (fallback `hk-grid-host`) on `channel=grid` and `hk-` (fallback `hk-host`) on `channel=stable`. `cmd/xk/root.go` MUST set Cobra root `Use` to `buildid.Current().BinaryName` (`hexokit-grid` vs `hexokit`). `cmd/xk/shell_init.go` MUST register zsh/bash completion for `hexokit-grid` and `xk-grid` on `channel=grid` (preserving `hexokit`/`xk`/`rk`/`run-kit` on `channel=stable`). `internal/selfpath` MUST recognize `hexokit-grid` in shll libexec paths and derive `<root>/bin/hexokit-grid` from `StableFor`.

- **GIVEN** `channel=grid` and OS hostname `"devbox.local"`
- **WHEN** `tailnet.DefaultHostname("devbox.local")` and `newRootCmd().Use` are evaluated
- **THEN** the hostname is `"hk-grid-devbox"` and Cobra root `Use` is `"hexokit-grid"`

### Desktop Shell & Prerelease Updates

#### R7: Side-by-Side Desktop App Identity (`app/desktop` and `internal/desktop`)
`app/desktop/electron-builder.grid.yml` MUST configure `appId: ai.shll.hexokit.grid`, `productName: HexoKit Grid`, and `artifactName: "hexokit-grid-desktop-${version}-${arch}.${ext}"`. `app/desktop/src/channel.ts` MUST parse `hexokitChannel` from `package.json` metadata (default `"stable"`) and drive `hosts-yaml.ts` (`~/.config/hexokit-grid/hosts.yaml` with no `run-kit` fallback), `local-daemon.ts` (`xk-grid` / `hexokit-grid` binary discovery), and `main.ts` (`PRODUCT_NAME`, Linux `app.setDesktopName("hexokit-grid-desktop.desktop")`, and skipping `Run Kit` legacy `userData` carry-forward/retirement on `grid`). `app/backend/internal/desktop.Installer` MUST populate channel-derived identity fields (`Channel`, `ProductName`, `AppBundleName`, `BundleID`, `AssetPrefix`, `LinuxDesktopEntryName`, `LinuxBinName`, `LinuxIconName`) from `buildid.Current()` in `New()`, disabling `Run Kit.app` and `run-kit-desktop-` fallbacks on `channel=grid`.

- **GIVEN** `channel=grid` in `internal/desktop.New()`
- **WHEN** `AppPath()` (darwin), `BundleID`, and Linux desktop integration paths are inspected
- **THEN** darwin resolves `/Applications/HexoKit Grid.app` with bundle ID `ai.shll.hexokit.grid`, Linux resolves `<state>/hexokit-grid/desktop`, `hexokit-grid-desktop.desktop`, icon `hexokit-grid-desktop`, and `~/.local/bin/hexokit-grid-desktop`, and `Run Kit.app` is ignored

- **GIVEN** Electron shell running with `hexokitChannel: "grid"`
- **WHEN** `resolveHostsYamlPath` and `rkCandidatePaths` run
- **THEN** `hosts.yaml` resolves to `$HOME/.config/hexokit-grid/hosts.yaml` (even if `$HOME/.config/run-kit` exists) and binary candidates look for `xk-grid` / `hexokit-grid` rather than `rk`

#### R8: Prerelease Update Feed for Desktop, CLI, and Ambient Updatecheck
On `channel=grid`:
1. `internal/desktop.Installer.ResolveRelease(ctx, "")` MUST query `/repos/<repo>/releases?per_page=100`, select the highest non-draft prerelease matching `v*-grid.*`, and match asset prefix `hexokit-grid-desktop-` (no legacy prefix fallback).
2. `xk-grid update` (`cmd/xk/upgrade.go`) MUST NOT delegate to stable `shll update hexokit` or Homebrew; it MUST resolve the latest non-draft `v*-grid.*` GitHub prerelease on `shllai/hexokit`, fetch `checksums.txt` and `hexokit-grid-<ver>-<os>-<arch>.tar.gz`, verify SHA256 fail-closed against `checksums.txt`, extract `hexokit-grid` to a staged temp file beside the running executable, atomically swap via rename (refreshing sibling `xk-grid` symlink when present), and execute `--post-swap` side effects (launcher check, stale autostart refresh, daemon restart if running, desktop update leg, code-server leg).
3. `internal/updatecheck` MUST query the `v*-grid.*` GitHub prerelease feed on `shllai/hexokit` (instead of stable `shll check-updates`'s `hexokit` row) so canary daemons compare against `v*-grid.*` prereleases only.
On `channel=stable`, all three paths MUST remain unchanged.

- **GIVEN** a mock GitHub API returning stable `v4.1.0` (`prerelease: false`), draft `v4.1.0-grid.9` (`draft: true, prerelease: true`), and prereleases `v4.1.0-grid.2` and `v4.1.0-grid.10`
- **WHEN** `channel=grid` resolves desktop update, CLI `xk-grid update`, and `updatecheck`
- **THEN** all three select `v4.1.0-grid.10`, ignore stable `v4.1.0` and draft `v4.1.0-grid.9`, and `xk-grid update` verifies SHA256 fail-closed against `checksums.txt` before swapping

### CI & Release Automation

#### R9: Prerelease GitHub Actions Workflow and Stable Release Guards
1. `.github/workflows/release-grid.yml` MUST trigger on `push: tags: ["v*-grid.*"]` and `workflow_dispatch` on `grid` (computing next `v<base>-grid.<N>` when no explicit tag is supplied), compile Go binaries with `-X hexokit/internal/buildid.rawChannel=grid`, package `hexokit-grid-<ver>-<os>-<arch>.tar.gz` containing `hexokit-grid` and relative symlink `xk-grid -> hexokit-grid`, package desktop bundles with `electron-builder.grid.yml` and `--config.extraMetadata.hexokitChannel=grid` (retaining macOS `codesign --verify --deep --strict`), generate `checksums.txt`, and publish with `--prerelease --latest=false` (never overwriting stable `latest`).
2. `.github/workflows/release.yml` MUST exclude `!v*-grid.*` from `on.push.tags` so canary tags never trigger the stable workflow.
3. `scripts/release.sh` MUST filter tags to plain stable `^v[0-9]+\.[0-9]+\.[0-9]+$` so existing `v*-grid.*` tags never break stable `patch`/`minor`/`major` tag bumps (covered by `scripts/test-release.sh`).
4. `scripts/build.sh` and `scripts/build-desktop.sh` MUST support optional `HEXOKIT_CHANNEL=grid` (default `stable`) for local canary builds without altering default stable builds.

- **GIVEN** a repo containing tags `v4.0.0` and `v4.1.0-grid.3`
- **WHEN** `scripts/release.sh patch` runs
- **THEN** it computes `v4.0.1` from `v4.0.0` and does not fail on `v4.1.0-grid.3`

### Design Decisions

#### Central `internal/buildid` Package with Closed-Set `Channel` Enum
**Decision**: Own build-time channel identity in `app/backend/internal/buildid` via a closed-set `Channel` type (`ChannelStable`, `ChannelGrid`), link-time `-X hexokit/internal/buildid.rawChannel=grid`, and a pure `Profile` struct.
**Why**: `internal/*` packages (`apphome`, `portpolicy`, `daemon`, `autostart`, `desktop`, `tailnet`, `updatecheck`) cannot import `main`; one central package eliminates scattered string comparisons, satisfies `code-quality.md`'s closed-set rule, and exposes a clean test seam to verify both channels in a single `go test` invocation.
**Rejected**: Stamping `main.channel` and threading a string into every package constructor (high churn across dozens of call sites); build tags (`//go:build grid`) (doubles compilation matrix for tests and prevents testing both profiles in one `go test ./...` run).
*Introduced by*: 261228-wni0-grid-canary-identity-prerelease

#### Sibling `.github/workflows/release-grid.yml` with `!v*-grid.*` Exclusion in `release.yml`
**Decision**: Publish Grid canary prereleases from a dedicated `.github/workflows/release-grid.yml` (named `Release Grid (Canary)`) and exclude `!v*-grid.*` in `release.yml`.
**Why**: Keeps stable `release.yml` untouched and risk-free, guarantees `.github/workflows/pages.yml` (`workflow_run: workflows: [Release]`) is never fired by canary tags, and isolates `workflow_dispatch` on `grid` from `main`.
**Rejected**: Branching inside `release.yml` with `if:` conditionals across every job (higher risk of accidentally publishing a canary tag as stable `latest` or triggering What's New Pages).
*Introduced by*: 261228-wni0-grid-canary-identity-prerelease

#### Fixed `$HOME/.config/hexokit-grid` Config Root Matching `apphome` Invariant
**Decision**: Keep `apphome.ConfigDir()` rooted at `$HOME/.config/<ActiveName()>` (`$HOME/.config/hexokit-grid` on `channel=grid`) and `StateDir()` at `${XDG_STATE_HOME:-$HOME/.local/state}/<ActiveName()>`, disabling all `run-kit` legacy fallbacks and isolating `LockStateHome`.
**Why**: `apphome.go`, `docs/memory/hexokit/configuration.md`, and `app/desktop/src/hosts-yaml.ts` deliberately fix the config root under `$HOME/.config` (never `$XDG_CONFIG_HOME`) so daemon, CLI, Electron shell, and pane agents never silently fork config paths; switching the leaf directory to `hexokit-grid` gives full side-by-side isolation while preserving that invariant.
**Rejected**: Reading `$XDG_CONFIG_HOME` only on `channel=grid` (creates a subtle divergence between Go `apphome` and Electron `hosts-yaml.ts` across GUI vs shell environments).
*Introduced by*: 261228-wni0-grid-canary-identity-prerelease

## Tasks

### Phase 1: Setup

- [x] T001 Create `app/backend/internal/buildid/buildid.go`, `app/backend/internal/buildid/prerelease.go`, and `app/backend/internal/buildid/buildid_test.go` implementing the closed-set `Channel` enum, `ParseChannel`, `rawChannel` ldflag, `Profile` table (`For`/`Current`/`OverrideForTest`), and `MatchesPrereleaseTag`/`ComparePrereleaseTags` with full unit tests <!-- R1 --> <!-- R2 -->

### Phase 2: Core Implementation

- [x] T002 Update `app/backend/internal/apphome/apphome.go`, `app/backend/internal/apphome/state_lock.go`, `app/backend/internal/homemigrate/homemigrate.go`, `app/backend/internal/homemigrate/legacyhomes.go`, `app/backend/internal/homemigrate/rkhome.go`, `app/backend/internal/settings/settings.go`, and `app/backend/internal/tmux/managedconf.go` to resolve `hexokit-grid` homes/locks and disable all legacy `run-kit`/`~/.rk` fallbacks and migrations on `channel=grid`, with unit tests in `apphome_test.go` and `homemigrate_test.go` <!-- R3 -->
- [x] T003 [P] Update `app/backend/internal/portpolicy/ports.env`, `app/backend/internal/portpolicy/portpolicy.go`, `app/backend/internal/config/config.go`, and `app/backend/internal/settings/settings.go` to add `PORTPOLICY_DAEMON_GRID_DEFAULT=6133` and `PORTPOLICY_GH_HOOKS_GRID=21901` and wire channel-aware default port resolution, with unit tests in `portpolicy_test.go` and `config_test.go` <!-- R4 -->
- [x] T004 [P] Update `app/backend/internal/daemon/daemon.go`, `app/backend/internal/daemon/ghhooks.go`, `app/backend/internal/daemon/autostart/launchd.go`, `app/backend/internal/daemon/autostart/launchd_start.go`, `app/backend/internal/daemon/autostart/systemd.go`, and `cmd/xk` daemon log/status call sites to resolve `rk-grid-daemon`, `rk-grid`, `hexokit-grid.daemon`, `hexokit-grid.daemon-start`, and `hexokit-grid.daemon.service` on `channel=grid`, with unit tests in `daemon_test.go`, `launchd_test.go`, `launchd_start_test.go`, and `systemd_test.go` <!-- R5 --> <!-- rework: replace remaining hardcoded daemon.ServerSocket / "rk-daemon" in internal/operatorloop, api/*, and internal/snapshot/restorable.go with daemon.ActiveServerSocket() and protect rk-grid-daemon symmetrically in internal/tmux/reaper.go -->
- [x] T005 [P] Update `app/backend/internal/tailnet/validate.go`, `app/backend/cmd/xk/root.go`, `app/backend/cmd/xk/shell_init.go`, and `app/backend/internal/selfpath/selfpath.go` for `hk-grid-` default Tailscale hostname prefix, `hexokit-grid` Cobra root `Use`, `hexokit-grid`/`xk-grid` shell completions, and `hexokit-grid` `selfpath` resolution, with unit tests in `validate_test.go`, `root_test.go`, `shell_init_test.go`, and `selfpath_test.go` <!-- R6 -->

### Phase 3: Integration & Edge Cases

- [x] T006 Add `app/desktop/electron-builder.grid.yml` and `app/desktop/src/channel.ts` (`channel.test.ts`), and update `app/desktop/src/hosts-yaml.ts`, `app/desktop/src/local-daemon.ts`, and `app/desktop/src/main.ts` (+ unit tests) to support side-by-side `HexoKit Grid.app` (`ai.shll.hexokit.grid`, isolated `userData`, `hexokit-grid` `hosts.yaml`, `xk-grid`/`hexokit-grid` CLI resolution, `hexokit-grid-desktop.desktop`, and skipped `Run Kit` legacy userData migration) <!-- R7 -->
- [x] T007 Update `app/backend/internal/desktop/desktop.go`, `installed.go`, `install.go`, `linux.go`, `integrate.go`, and `release.go` (plus `app/backend/cmd/xk/desktop.go`) to derive desktop bundle/asset/Linux integration identity from `buildid.Current()`, disable `Run Kit.app`/`run-kit-desktop-` fallbacks on `channel=grid`, and resolve latest `v*-grid.*` prereleases from `/repos/<repo>/releases`, with unit tests in `release_test.go`, `installed_test.go`, `install_test.go`, and `linux_test.go` <!-- R7 --> <!-- R8 --> <!-- rework: use buildid.Current().ShortAlias in cmd/xk/desktop.go status hints and restore doc comments in internal/desktop/reintegrate.go -->
- [x] T008 Update `app/backend/cmd/xk/upgrade.go` and `app/backend/internal/updatecheck/updatecheck.go` so `xk-grid update` performs direct SHA256-verified self-update from the latest `v*-grid.*` GitHub prerelease tarball + `checksums.txt` followed by `--post-swap` side effects, and `updatecheck` checks the `v*-grid.*` prerelease feed on `channel=grid`, with unit tests in `upgrade_test.go` and `updatecheck_test.go` <!-- R8 --> <!-- rework: re-exec newly swapped binary with ["update", "--post-swap"] (forwarding --quiet) behind a test seam instead of calling runUpdatePostSwap in-process after os.Rename; unify GitHub token lookup across upgrade.go/updatecheck.go -->
- [x] T009 Add `.github/workflows/release-grid.yml`, add `!v*-grid.*` tag exclusion to `.github/workflows/release.yml`, update `scripts/release.sh` (and `scripts/test-release.sh`) to ignore `v*-grid.*` prerelease tags on stable bumps, and add optional `HEXOKIT_CHANNEL=grid` support to `scripts/build.sh` and `scripts/build-desktop.sh` <!-- R9 --> <!-- rework: replace release.yml:44 git tag --sort=-v:refname | head -1 with ./scripts/latest-release-tag.sh -->

### Phase 4: Polish

- [x] T010 Run full verification (`just test-backend`, `just test-release`, `just lint`, and `app/desktop` compile + `pnpm test`) and verify a `channel=grid` `go build -ldflags "-X hexokit/internal/buildid.rawChannel=grid"` binary compiles cleanly and prints `hexokit-grid version ...` <!-- R1 --> <!-- R9 --> <!-- rework: re-run verification after Cycle 1 fixes -->

## Execution Order

- T001 blocks T002–T005, T007, T008
- T002, T003, T004, T005 can run in parallel after T001
- T006 (Electron desktop shell) is independent of T002–T005
- T007 and T008 depend on T001, T002, T004, T005
- T009 depends on T001 and T006 (references `-X hexokit/internal/buildid.rawChannel=grid` and `app/desktop/electron-builder.grid.yml`)
- T010 runs last after all implementation tasks complete

## Acceptance

### Functional Completeness

- [x] A-001 R1: `internal/buildid` defines closed-set `Channel` (`ChannelStable`, `ChannelGrid`) with `ParseChannel`, link-time `rawChannel`, pure `For`/`Current` profiles, and test override seam; compiling with `-X hexokit/internal/buildid.rawChannel=grid` resolves the complete `ChannelGrid` profile
- [x] A-002 R2: `MatchesPrereleaseTag` and `ComparePrereleaseTags` accept `v*-grid.*` tags only and sort semver + numeric `-grid.<N>` suffixes correctly
- [x] A-003 R3: On `channel=grid`, `apphome.ConfigDir()` resolves `$HOME/.config/hexokit-grid`, `apphome.StateDir()` resolves `${XDG_STATE_HOME:-$HOME/.local/state}/hexokit-grid`, `LockStateHome` uses a channel-isolated lock target, `UnmigratedExistingInstall()` returns `false`, and `homemigrate` / legacy `~/.rk` fallbacks are no-ops
- [x] A-004 R4: `ports.env` declares `PORTPOLICY_DAEMON_GRID_DEFAULT=6133` and `PORTPOLICY_GH_HOOKS_GRID=21901`; `config.Load()` resolves port `6133` (code-server `6135`) on `channel=grid` and `6123` (code-server `6125`) on `channel=stable`
- [x] A-005 R5: On `channel=grid`, daemon resolves socket/session `rk-grid-daemon` and cache dir `rk-grid`; macOS autostart uses label `hexokit-grid.daemon` (and `hexokit-grid.daemon-start`) and Linux systemd uses `hexokit-grid.daemon.service`
- [x] A-006 R6: On `channel=grid`, `tailnet.DefaultHostname` / `DefaultHostnameFrom` prefix with `hk-grid-` (fallback `hk-grid-host`), Cobra root `Use` is `hexokit-grid`, `shell-init` completes `hexokit-grid`/`xk-grid`, and `selfpath` handles `hexokit-grid`
- [x] A-007 R7: `app/desktop/electron-builder.grid.yml` sets `appId: ai.shll.hexokit.grid`, `productName: HexoKit Grid`, `artifactName: hexokit-grid-desktop-${version}-${arch}.${ext}`; Electron shell reads `hexokitChannel` to isolate `hosts.yaml`, CLI binary discovery (`xk-grid`/`hexokit-grid`), Linux desktop name, and skip `Run Kit` legacy userData migration; Go `internal/desktop` mirrors `HexoKit Grid.app` / `ai.shll.hexokit.grid` / `hexokit-grid-desktop-*`
- [x] A-008 R8: On `channel=grid`, `xk-grid desktop` (`internal/desktop`), `xk-grid update` (`cmd/xk/upgrade.go`), and `internal/updatecheck` resolve the latest non-draft `v*-grid.*` GitHub prerelease on `shllai/hexokit`, and `xk-grid update` verifies SHA256 fail-closed against `checksums.txt` before atomic binary swap + post-swap side effects
- [x] A-009 R9: `.github/workflows/release-grid.yml` builds and publishes `hexokit-grid-<ver>-<os>-<arch>.tar.gz` (containing `hexokit-grid` + `xk-grid`), desktop bundles, and `checksums.txt` as a GitHub Prerelease (`--prerelease --latest=false`), `.github/workflows/release.yml` excludes `!v*-grid.*`, `scripts/release.sh` ignores `v*-grid.*` tags on stable bumps, and `scripts/build.sh` / `scripts/build-desktop.sh` honor optional `HEXOKIT_CHANNEL=grid`

### Behavioral Correctness

- [x] A-010 R1: Default `channel=stable` builds preserve every existing behavior — `apphome` (`hexokit` + `run-kit` dual-read), port `6123`, `rk-daemon`, `ai.shll.hexokit.daemon` / `hexokit-daemon.service`, `hk-` Tailscale prefix, `HexoKit.app` / `ai.shll.run-kit`, and `/releases/latest` + `shll update hexokit` — with zero regressions across existing backend, release, and desktop test suites

### Scenario Coverage

- [x] A-011 R3: Unit tests prove `channel=grid` ignores pre-existing `run-kit` config/state directories and never pins legacy port `3000` or invokes `homemigrate`
- [x] A-012 R8: Unit tests with mock GitHub Releases responses prove `channel=grid` selects `v4.1.0-grid.10` over `v4.1.0-grid.2`, ignores stable `v4.1.0` and draft `v4.1.0-grid.9`, and refuses a SHA256 mismatch fail-closed without mutating the target binary
- [x] A-013 R9: `scripts/test-release.sh` proves `scripts/release.sh patch` computes `v4.0.1` when `v4.0.0` and `v4.1.0-grid.3` tags both exist

### Edge Cases & Error Handling

- [x] A-014 R1: `ParseChannel` rejects unknown channel strings and `init()` panics on an invalid `rawChannel` ldflag
- [x] A-015 R8: Missing `v*-grid.*` prereleases, HTTP 403/429 GitHub rate limits, missing `checksums.txt` entry, or corrupt tarball return clear, actionable errors without leaving partial binaries on disk

### Code Quality

- [x] A-016 Pattern consistency: New Go and TypeScript code follows repository naming, seam-injection, and test conventions (`*_test.go`, `*.test.ts`)
- [x] A-017 Closed-set enum discipline: `buildid.Channel` uses typed constants and `ParseChannel`; every `switch` over `Channel` passes `just lint` (`exhaustive`) without raw conversions outside `internal/buildid`
- [x] A-018 No unnecessary duplication: Prerelease tag matching/comparison and profile definitions live once in `internal/buildid` and are reused across `internal/desktop`, `cmd/xk`, and `internal/updatecheck`
- [x] A-019 Subprocess safety: All Go subprocess calls use `exec.CommandContext` with bounded timeouts and explicit argument slices (Constitution I)
- [x] A-020 Fast feedback: All backend, release, lint, and desktop unit tests complete cleanly well within the 5-minute target (6-minute wall timeout)

### Security

- [x] A-021 R8: `xk-grid update` verifies the downloaded tarball's SHA256 against `checksums.txt` fail-closed and validates archive entry names (rejecting path traversal / unexpected members) before writing or swapping executables

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/backend/internal/tmux/managedconf.go:28` (`managedHeaderSuffix`) — replaced in production by `activeManagedHeaderSuffix()`; only referenced by two assertions in `managedconf_test.go`
- `app/backend/internal/tmux/reaper.go:23` (`productionDaemonServer`) — replaced in production by `isProductionDaemonServer()` using `buildid.For(...)`; only referenced by `reaper_test.go` and `tmux_test.go`
- `app/backend/internal/daemon/autostart/launchd.go:30` (`launchdLabel`), `launchd_start.go:27` (`launchdStartLabel`), and `systemd.go:25` (`systemdUnitName`) — replaced in production by `activeLaunchdLabel()` / `activeLaunchdStartLabel()` / `activeSystemdUnitName()`; kept only for stable unit test assertions
- `app/backend/internal/desktop/desktop.go:59` (`assetPrefix`) and `app/backend/internal/desktop/integrate.go:15` (`linuxDesktopEntryName`) — replaced in production by `ins.assetPrefix()` and `ins.linuxDesktopEntryName()`; kept only for one unit test assertion each

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Place `MatchesPrereleaseTag` and `ComparePrereleaseTags` in `app/backend/internal/buildid/prerelease.go` alongside `Channel` and `Profile`. | Single dependency for `internal/desktop`, `internal/updatecheck`, and `cmd/xk` with zero duplicate tag parsing. | S:85 R:90 A:95 D:90 |
| 2 | Confident | Validate tar member names during `xk-grid update` extraction (extracting only exact basename `hexokit-grid`, rejecting `..`/absolute paths and bounding extracted bytes) and stage the temp binary in `filepath.Dir(target)` so `os.Rename` is atomic on the same filesystem. | Prevents archive traversal and cross-device rename failures while keeping zero external dependencies. | S:75 R:90 A:95 D:85 |
| 3 | Confident | Keep `app/desktop/electron-builder.yml` unchanged for stable and add sibling `app/desktop/electron-builder.grid.yml` for canary builds. | Avoids any risk of perturbing stable desktop packaging while keeping `release-grid.yml` and `build-desktop.sh` explicit and readable. | S:85 R:90 A:90 D:85 |

3 assumptions (1 certain, 2 confident, 0 tentative).
