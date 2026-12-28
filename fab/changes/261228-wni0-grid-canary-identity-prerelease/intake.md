# Intake: Add hexokit-grid (xk-grid) Canary Build Identity and Prerelease Pipeline

**Change**: 261228-wni0-grid-canary-identity-prerelease
**Created**: 2026-12-28

## Origin

Initiated from Linear Plan Machine issue `SHL-122` under **The Grid Project** (`a8be2eda5241`, base branch `grid`, authority `deliver`, merge mode `merge-auto`). One-shot invocation via `/fab-new`.

> **Issue Brief: SHL-122 — GR7a · Add hexokit-grid (xk-grid) canary build identity and prerelease pipeline**
> - Kind: `build`
> - Issue URL: https://linear.app/shllai/issue/SHL-122/gr7a-add-hexokit-grid-xk-grid-canary-build-identity-and-prerelease
> - Base branch: `grid`
>
> Add a side-by-side Canary / Insiders install identity (`hexokit-grid` / `xk-grid`, like VS Code Insiders) in `shllai/hexokit` on branch `grid`, so Grid can run next to stable `hexokit` with completely independent daemon, state, desktop app, and `shll update` cycles.
>
> **Scope:**
> - **Canary Build Identity (build-time ldflags / profile `channel=grid`):**
>   - Binary & aliases: `hexokit-grid` / `xk-grid`.
>   - Isolated `apphome`: `$XDG_STATE_HOME/hexokit-grid` and `$XDG_CONFIG_HOME/hexokit-grid` (zero state/lock collision with stable `hexokit`).
>   - Separate default port (`6133` vs stable `6123` in `portpolicy`), launchd/systemd service label (`hexokit-grid.daemon`), and Tailscale/local metadata.
>   - Separate macOS desktop app identity: `HexoKit Grid.app` (bundle ID `ai.shll.hexokit.grid`) so both desktop apps install and run side by side.
>   - Self-update (`xk-grid update`, `xk-grid desktop update`) resolves latest `v*-grid.*` GitHub prerelease on `shllai/hexokit`.
> - **Prerelease Workflow (`.github/workflows/release.yml` or sibling `release-grid.yml`):**
>   - On `v*-grid.*` tags (or manual dispatch on `grid`), build and publish `hexokit-grid-<ver>-<os>-<arch>.tar.gz` (containing `hexokit-grid` / `xk-grid`), desktop bundle, and `checksums.txt` as a **GitHub Prerelease** (never overwriting stable `latest` release).
>
> **Acceptance:**
> - Unit tests verify `channel=grid` resolves isolated `apphome`, port `6133`, service label, desktop bundle ID, and `v*-grid.*` update feed without affecting default `channel=stable` builds (≤5 min, 6 min wall timeout).
> - One PR to `shllai/hexokit` targeting `grid` referencing `SHL-122` (`(SHL-122)` in title, `Closes SHL-122` in body).

## Why

HexoKit's mixed-surface Grid UI (Terminal, Webview, VS Code, GUI over the Rust `shllai/hexomux` HMXP v1 engine) is being qualified on the `grid` branch across desktop, mobile, and WAN workloads (1–256 live streams) prior to replacing stable `hexokit`. Today, every build shares one hardcoded identity:

1. **On-disk state & config collision** — `internal/apphome` resolves `hexokit` (dual-reading `run-kit`), so installing a Grid build on a developer's machine shares `config.yaml`, `hosts.yaml`, `grid/state.db`, `tsnet/`, `code-server/`, `cron/`, `snapshots/`, and `LockStateHome` with stable `hexokit`.
2. **Daemon & port collision** — `internal/portpolicy` defaults to port `6123` (code-server `6125`, gh-hooks `21900`), `internal/daemon` binds the single `rk-daemon` tmux socket/session, `internal/daemon/autostart` registers `ai.shll.hexokit.daemon` / `hexokit-daemon.service`, and `internal/tailnet` derives `hk-<host>`. Running both daemons side by side is impossible without manual env overrides.
3. **Desktop app & release collision** — `app/desktop/electron-builder.yml` packages `HexoKit.app` (`ai.shll.run-kit`, `userData: HexoKit`), `internal/desktop` installs to `/Applications/HexoKit.app` and queries `/releases/latest`, and `.github/workflows/release.yml` triggers on every `v*` tag and publishes as a non-prerelease latest release. Pushing a `v*-grid.*` tag today would overwrite stable `latest` and break `scripts/release.sh`'s tag arithmetic.

Introducing a compile-time canary build identity (`channel=grid`) — modeled on VS Code Insiders — lets developers and testers install, autostart, update, and run `hexokit-grid` / `xk-grid` and `HexoKit Grid.app` directly alongside stable `hexokit` and `HexoKit.app` with zero shared mutable state and zero risk to stable releases.

## What Changes

### 1. Build Identity Package (`app/backend/internal/buildid`)

Add a central, zero-dependency package `app/backend/internal/buildid` that owns the build-time channel enum and every channel-derived identity value so no downstream package duplicates channel conditionals:

- **Closed-set enum** (per `fab/project/code-quality.md`):
  ```go
  package buildid

  type Channel string

  const (
      ChannelStable Channel = "stable"
      ChannelGrid   Channel = "grid"
  )

  func ParseChannel(s string) (Channel, error)
  ```
  - `ParseChannel("")` and `ParseChannel("stable")` return `ChannelStable`; `ParseChannel("grid")` returns `ChannelGrid`; any other value returns an error.
- **Build-time ldflag variable**:
  ```go
  // Stamped by release-grid CI: -X hexokit/internal/buildid.rawChannel=grid
  var rawChannel = "stable"
  ```
  `init()` parses `rawChannel` via `ParseChannel` and panics on an invalid value (fail-closed on misconfigured build flags).
- **Test seam**: expose `OverrideForTest(ch Channel) (restore func())` (or `SetForTest(t testing.TB, ch Channel)`) guarded cleanly so unit tests across all packages can exercise both `ChannelStable` and `ChannelGrid` in the same `go test` run without mutating global state permanently.
- **`Profile` struct** returned by `Current() Profile` and `For(ch Channel) Profile`:

| Field | `ChannelStable` (default) | `ChannelGrid` (`channel=grid`) |
|---|---|---|
| `Channel` | `ChannelStable` | `ChannelGrid` |
| `BinaryName` | `"hexokit"` | `"hexokit-grid"` |
| `ShortAlias` | `"xk"` | `"xk-grid"` |
| `CLIInvocationAliases` | `[]string{"xk", "rk", "run-kit"}` | `[]string{"xk-grid"}` |
| `HomeName` | `"hexokit"` | `"hexokit-grid"` |
| `UseLegacyHomeFallback` | `true` | `false` |
| `DaemonSocket` | `"rk-daemon"` | `"rk-grid-daemon"` |
| `DaemonSession` | `"rk-daemon"` | `"rk-grid-daemon"` |
| `DaemonCacheDir` | `"rk"` | `"rk-grid"` |
| `LaunchdLabel` | `"ai.shll.hexokit.daemon"` | `"hexokit-grid.daemon"` |
| `LaunchdStartLabel` | `"ai.shll.hexokit.daemon-start"` | `"hexokit-grid.daemon-start"` |
| `SystemdUnitName` | `"hexokit-daemon.service"` | `"hexokit-grid.daemon.service"` |
| `TailnetHostnamePrefix` | `"hk-"` | `"hk-grid-"` |
| `TailnetFallbackHost` | `"hk-host"` | `"hk-grid-host"` |
| `DesktopProductName` | `"HexoKit"` | `"HexoKit Grid"` |
| `DesktopAppBundleName` | `"HexoKit.app"` | `"HexoKit Grid.app"` |
| `DesktopBundleID` | `"ai.shll.run-kit"` | `"ai.shll.hexokit.grid"` |
| `DesktopAssetPrefix` | `"hexokit-desktop-"` | `"hexokit-grid-desktop-"` |
| `DesktopLinuxEntryName` | `"hexokit-desktop.desktop"` | `"hexokit-grid-desktop.desktop"` |
| `DesktopLinuxBinName` | `"hexokit-desktop"` | `"hexokit-grid-desktop"` |
| `DesktopLinuxIconName` | `"hexokit-desktop"` | `"hexokit-grid-desktop"` |
| `TarballPrefix` | `"hexokit-"` | `"hexokit-grid-"` |
| `IsPrereleaseChannel` | `false` | `true` |
| `PrereleaseMarker` | `""` | `"-grid."` |

- Also provide pure prerelease tag matching and ordering helpers in `internal/buildid` (or `internal/prerelease`) shared by CLI update, desktop update, and ambient `updatecheck`:
  - `MatchesPrereleaseTag(tag string, ch Channel) bool` — for `ChannelGrid`, matches `v<major>.<minor>.<patch>-grid.<N>` (and generally `v*-grid.*`, rejecting non-`v` tags and non-grid tags).
  - `ComparePrereleaseTags(a, b string) int` — compares semver core `major.minor.patch` numerically, then numeric `-grid.<N>` identifier (e.g. `v4.1.0-grid.10` > `v4.1.0-grid.2`), with deterministic fallback for non-numeric suffixes.

### 2. Isolated `apphome`, Lock Isolation, and Legacy-Migration Guard

- **`app/backend/internal/apphome/apphome.go`**:
  - Keep `const Name = "hexokit"` and `const LegacyName = "run-kit"` exported so existing stable callers/tests remain compatible, and add `ActiveName() string` returning `buildid.Current().HomeName`.
  - `NewConfigDir()` and `NewStateDir()` join `configRoot()` / `stateRoot()` with `ActiveName()`.
  - `resolve(root string)`: when `!buildid.Current().UseLegacyHomeFallback`, return `filepath.Join(root, ActiveName())` directly — never falling back to `LegacyName` (`"run-kit"`).
  - `UnmigratedExistingInstall()`: return `false` immediately when `!buildid.Current().UseLegacyHomeFallback`, so `channel=grid` never triggers the legacy port-`3000` virtual pin or home migration even when `~/.config/run-kit` exists on the machine.
  - Keep `configRoot()` fixed at `$HOME/.config` (matching HexoKit's documented invariant for daemon + CLI + pane-agent consistency and `app/desktop/src/hosts-yaml.ts`) and `stateRoot()` at `${XDG_STATE_HOME:-$HOME/.local/state}` — yielding `$HOME/.config/hexokit-grid` and `${XDG_STATE_HOME:-$HOME/.local/state}/hexokit-grid`. All state leaf resolvers (`GridDir`, `MuxDir`, `AgentStateDir`, `TailnetDir`, `LogsDir`, `DesktopDir`, `CodeServerBinDir`, `CodeServerProfileDir`, `OpenAIMCPDir`, `VAPIDPath`, `PushSubscriptionsPath`, `AnnouncementsPath`, `ContextsDir`, `LinearKeyPath`, `HomeSeededPath`) automatically inherit `StateDir()`.
- **`app/backend/internal/apphome/state_lock.go`**:
  - For `ChannelStable`, keep locking `stateRoot()` to serialize `run-kit` → `hexokit` migration with `xk context save`.
  - For `ChannelGrid`, lock a channel-scoped lock file or directory under `stateRoot()` (e.g. `<stateRoot>/hexokit-grid` ensured with `0o700`, or `<stateRoot>/.hexokit-grid.lock`) so `channel=grid` has zero flock contention with stable `hexokit`.
- **`app/backend/internal/homemigrate/` & `internal/settings/`**:
  - `homemigrate.Migrate`, `homemigrate.MoveRKTenants`, and `homemigrate.DeleteLegacyHomes` short-circuit as no-ops when `!buildid.Current().UseLegacyHomeFallback`, guaranteeing a canary daemon never migrates or deletes stable's `run-kit` or `~/.rk` directories.
  - `internal/settings`: skip the legacy `~/.rk/settings.yaml` fallback-read and breadcrumb rename when `!buildid.Current().UseLegacyHomeFallback`.
  - `internal/tmux/managedconf.go`: when `!buildid.Current().UseLegacyHomeFallback`, stamp the managed header with `~/.config/hexokit-grid/tmux.d/` and do not treat `run-kit` headers as owned.

### 3. Port Policy & Config Defaults (`internal/portpolicy`, `internal/config`, `internal/settings`)

- **`app/backend/internal/portpolicy/ports.env`**:
  - Add:
    ```sh
    # Canary Grid daemon default (channel=grid). Dev backend = +1 (6134), code-server = +2 (6135).
    PORTPOLICY_DAEMON_GRID_DEFAULT=6133
    # Canary Grid `xk-grid operator hooks serve` loopback receiver port.
    PORTPOLICY_GH_HOOKS_GRID=21901
    ```
  - Keep `PORTPOLICY_DAEMON_DEFAULT=6123` and `PORTPOLICY_GH_HOOKS=21900` unchanged.
- **`app/backend/internal/portpolicy/portpolicy.go`**:
  - Parse and export `DaemonGridDefault` (`6133`) and `GHHooksGrid` (`21901`), requiring both keys in `parse()`.
  - Add `DaemonDefaultFor(ch buildid.Channel) int` (`6123` for `ChannelStable`, `6133` for `ChannelGrid`), `ActiveDaemonDefault() int`, `GHHooksFor(ch buildid.Channel) int` (`21900` vs `21901`), and `ActiveGHHooks() int`.
  - Ensure `Reserved()` includes the active `gh-hooks` port (keeping `Summary()` byte-identical for `ChannelStable`).
- **`app/backend/internal/config/config.go`**:
  - `daemonDefaultPort()` returns `portpolicy.ActiveDaemonDefault()` (`6133` on `channel=grid`, `6123` on `channel=stable`), applying the `DaemonLegacy` (`3000`) virtual pin only when `buildid.Current().UseLegacyHomeFallback && !settings.ConfigRootOverridden() && apphome.UnmigratedExistingInstall()`.
  - `ResolvedCodeServerPort()` automatically derives `6135` (`6133 + 2`) on `channel=grid` when `RK_CODE_SERVER_PORT` is unset.
- **`app/backend/internal/settings/settings.go`**:
  - Update the `port` registry entry's default metadata/display to reflect `portpolicy.ActiveDaemonDefault()` so `GET /api/settings` reports `"6133"` on `channel=grid` and `"6123"` on `channel=stable`.

### 4. Daemon Isolation & OS Autostart Service Labels (`internal/daemon`, `internal/daemon/autostart`)

- **`app/backend/internal/daemon/daemon.go`**:
  - Keep exported constants `ServerSocket = "rk-daemon"` and `SessionName = "rk-daemon"` for stable backwards compatibility, and add channel-aware resolution:
    - `ActiveServerSocket() string` returns the test-override `serverSocket` when overridden in tests, else `buildid.Current().DaemonSocket` (`"rk-daemon"` on stable, `"rk-grid-daemon"` on grid).
    - `ActiveSessionName() string` returns `buildid.Current().DaemonSession` (`"rk-daemon"` vs `"rk-grid-daemon"`).
    - `daemonLogPath()` uses `buildid.Current().DaemonCacheDir` (`"rk"` vs `"rk-grid"`).
    - Only probe `LegacySessionName` (`"rk"`) on `Stop()`/`Restart()` when `buildid.Current().UseLegacyHomeFallback` is true, so `xk-grid daemon stop` never touches a legacy stable `rk` session.
  - Because every sibling session (`rk-jobs`, `rk-code-server`, `rk-gui`, `rk-openai-mcp`, `rk-gh-hooks`) lives on the daemon's own tmux socket (`ActiveServerSocket()`), isolating the daemon socket isolates all sibling sessions automatically.
  - Update `cmd/xk` daemon status/start/stop/restart/upgrade log lines and `internal/daemon/ghhooks.go` default receiver port (`portpolicy.ActiveGHHooks()`) to use the active socket/session/port accessors.
- **`app/backend/internal/daemon/autostart/launchd.go` & `launchd_start.go`**:
  - Replace hardcoded `launchdLabel` reads with `activeLaunchdLabel()` → `buildid.Current().LaunchdLabel` (`"ai.shll.hexokit.daemon"` on stable, `"hexokit-grid.daemon"` on grid).
  - Replace hardcoded `launchdStartLabel` reads with `activeLaunchdStartLabel()` → `buildid.Current().LaunchdStartLabel` (`"ai.shll.hexokit.daemon-start"` on stable, `"hexokit-grid.daemon-start"` on grid).
  - Plist path resolves to `~/Library/LaunchAgents/<activeLaunchdLabel()>.plist`.
- **`app/backend/internal/daemon/autostart/systemd.go`**:
  - Replace hardcoded `systemdUnitName` reads with `activeSystemdUnitName()` → `buildid.Current().SystemdUnitName` (`"hexokit-daemon.service"` on stable, `"hexokit-grid.daemon.service"` on grid).
  - Render unit `Description=` using `buildid.Current().DesktopProductName` (`HexoKit` vs `HexoKit Grid`) and comment CLI name using `buildid.Current().ShortAlias` (`xk` vs `xk-grid`).

### 5. Tailscale, CLI Root, Shell Init, and `selfpath` Identity

- **`app/backend/internal/tailnet/validate.go`**:
  - `DefaultHostname` and `DefaultHostnameFrom` read `buildid.Current().TailnetHostnamePrefix` (`"hk-"` on stable, `"hk-grid-"` on grid) and `buildid.Current().TailnetFallbackHost` (`"hk-host"` vs `"hk-grid-host"`).
  - Combined with `apphome.TailnetDir()` → `<state>/hexokit-grid/tsnet`, the canary daemon enrolls as an independent Tailscale node (`hk-grid-<host>`) with isolated WireGuard keys.
- **`app/backend/cmd/xk/root.go`**:
  - Set Cobra root `Use: buildid.Current().BinaryName` (`"hexokit"` vs `"hexokit-grid"`) and channel-appropriate `Short`. `--version` prints `hexokit-grid version v<ver>` on grid and `hexokit version v<ver>` on stable. `help-dump`'s `tool` field follows `root.Name()` automatically.
- **`app/backend/cmd/xk/shell_init.go`**:
  - Bind zsh/bash completions to `buildid.Current().BinaryName` plus `buildid.Current().CLIInvocationAliases` (`hexokit-grid` + `xk-grid` on grid; `hexokit` + `xk`/`rk`/`run-kit` on stable).
- **`app/backend/internal/selfpath/selfpath.go`**:
  - Recognize `hexokit-grid` alongside `hexokit`/`run-kit` in shll libexec paths (`<root>/libexec/hexokit-grid/<ver>/...`) and return `<root>/bin/<buildid.Current().BinaryName>` from `StableFor`.

### 6. Desktop App Identity (`app/desktop` & `app/backend/internal/desktop`)

- **Electron packaging config (`app/desktop/electron-builder.grid.yml`)**:
  - Add sibling Electron Builder config mirroring `electron-builder.yml` with canary overrides:
    ```yaml
    appId: ai.shll.hexokit.grid
    productName: HexoKit Grid
    artifactName: "hexokit-grid-desktop-${version}-${arch}.${ext}"
    ```
  - Pass `--config.extraMetadata.hexokitChannel=grid` alongside `--config.extraMetadata.version=<ver>` during packaging so the compiled Electron runtime knows its build channel.
  - Because Electron derives `app.getPath("userData")` from `productName`, `HexoKit Grid.app` automatically gets an isolated `userData` directory (`~/Library/Application Support/HexoKit Grid` on macOS, `~/.config/HexoKit Grid` on Linux) and its own `requestSingleInstanceLock()` — running side by side with `HexoKit.app` with zero Chromium LevelDB or store collision.
- **Electron runtime channel awareness (`app/desktop/src/`)**:
  - Add an electron-free helper module `app/desktop/src/channel.ts` (`DesktopChannel = "stable" | "grid"`, `parseDesktopChannel(raw)`, `channelProfile(ch)`) reading `package.json`'s `hexokitChannel` (default `"stable"`):
    - `productName`: `"HexoKit"` vs `"HexoKit Grid"`
    - `configHomeName`: `"hexokit"` vs `"hexokit-grid"` (with `useLegacyFallback: true` on stable, `false` on grid)
    - `cliBinaryCandidates`: `["rk"]` on stable vs `["xk-grid", "hexokit-grid"]` on grid
    - `linuxDesktopEntryName`: `"hexokit-desktop.desktop"` vs `"hexokit-grid-desktop.desktop"`
    - `skipLegacyUserDataMigration`: `false` on stable vs `true` on grid
  - Wire `channelProfile` into:
    - `app/desktop/src/hosts-yaml.ts` (`resolveHostsYamlPath` accepts optional channel/home config; defaults to stable behavior so all existing unit tests remain untouched).
    - `app/desktop/src/local-daemon.ts` (`rkCandidatePaths` / `resolveRkBinary` accept optional binary names; defaults to `"rk"` on stable, uses `["xk-grid", "hexokit-grid"]` on grid).
    - `app/desktop/src/main.ts`: set `PRODUCT_NAME`, Linux `app.setDesktopName(...)`, pass channel options to `resolveHostsYamlPath` and `rkCandidatePaths`, and guard `carryForwardLegacyUserData` / `retireLegacyUserData` behind `!profile.skipLegacyUserDataMigration` so `HexoKit Grid.app` never steals or deletes a legacy `Run Kit` directory.
- **Go desktop installer (`app/backend/internal/desktop/`)**:
  - Add channel-derived fields on `Installer` (populated in `New()` from `buildid.Current()`, so parallel unit tests can construct both stable and grid `Installer` instances without racing on package globals):
    - `Channel` (`buildid.Channel`)
    - `ProductName` (`"HexoKit"` vs `"HexoKit Grid"`)
    - `AppBundleName` (`"HexoKit.app"` vs `"HexoKit Grid.app"`)
    - `BundleID` (`"ai.shll.run-kit"` vs `"ai.shll.hexokit.grid"`)
    - `AssetPrefix` (`"hexokit-desktop-"` vs `"hexokit-grid-desktop-"`)
    - `LinuxDesktopEntryName` (`"hexokit-desktop.desktop"` vs `"hexokit-grid-desktop.desktop"`)
    - `LinuxBinName` (`"hexokit-desktop"` vs `"hexokit-grid-desktop"`)
    - `LinuxIconName` (`"hexokit-desktop"` vs `"hexokit-grid-desktop"`)
  - When `ins.Channel == buildid.ChannelGrid`, disable `legacyAppBundleName` (`Run Kit.app`) and `legacyAssetPrefix` (`run-kit-desktop-`) fallbacks in `installed.go`, `install.go`, and `release.go`, and render `integrate.go`'s `.desktop` entry with `Name=HexoKit Grid`, `Icon=hexokit-grid-desktop`, `StartupWMClass=HexoKit Grid`, and `~/.local/bin/hexokit-grid-desktop`.
  - `DefaultInstallDirFor("linux")` already delegates to `apphome.DesktopDir()`, which resolves to `<state>/hexokit-grid/desktop` on `channel=grid`.

### 7. Prerelease Self-Update Feeds (`internal/desktop/release.go`, `cmd/xk/upgrade.go`, `internal/updatecheck`)

- **Desktop prerelease resolution (`app/backend/internal/desktop/release.go`)**:
  - In `ResolveRelease(ctx, tag)`:
    - When `tag != ""`: fetch `/repos/<repo>/releases/tags/<normalizedTag>` as before.
    - When `tag == ""` and `ins.Channel == buildid.ChannelStable`: fetch `/repos/<repo>/releases/latest` as before.
    - When `tag == ""` and `ins.Channel == buildid.ChannelGrid`: fetch `/repos/<repo>/releases?per_page=100`, decode `[]ghRelease` (including `draft` and `prerelease` booleans), filter to `!draft && prerelease && buildid.MatchesPrereleaseTag(rel.TagName, buildid.ChannelGrid)`, pick the highest tag via `buildid.ComparePrereleaseTags`, and match the asset starting with `ins.AssetPrefix` (`"hexokit-grid-desktop-"`) and ending with `"-<arch><ext>"`. Return a clear error (`no grid prerelease found in <repo>`) if none match.
- **CLI prerelease self-update (`app/backend/cmd/xk/upgrade.go`)**:
  - When `buildid.Current().Channel == buildid.ChannelGrid` (and not `--post-swap`):
    - Do NOT delegate to `shll update hexokit` or query Homebrew `sahil87/tap/hexokit` (both target stable).
    - Resolve the latest non-draft `v*-grid.*` prerelease from GitHub Releases API (`/repos/shllai/hexokit/releases?per_page=100`, honoring `GITHUB_TOKEN` when set, with seamable API base + HTTP client for unit tests).
    - Locate tarball asset `hexokit-grid-<ver>-<os>-<arch>.tar.gz` and `checksums.txt`.
    - Download `checksums.txt` and the tarball under bounded context timeouts, verify the tarball's SHA256 digest fail-closed against `checksums.txt`, extract `hexokit-grid` to a staged temp file in the executable's directory, atomically swap via `os.Rename` (preserving executable mode `0o755`), ensure sibling `xk-grid` symlink points to `hexokit-grid` if present, and then run `--post-swap` side effects (launcher repoint, stale autostart refresh, daemon restart if `daemon.IsRunning()`, desktop update leg for `HexoKit Grid.app` / `<state>/hexokit-grid/desktop`, and best-effort code-server leg).
    - When running version already equals the latest prerelease version, print `Already up to date (v<ver>).` and still run the desktop + code-server legs (matching stable umbrella update semantics).
  - When `buildid.Current().Channel == buildid.ChannelStable`: existing `shll update hexokit` / Homebrew fallback behavior is completely unchanged.
- **Ambient daemon update checker (`app/backend/internal/updatecheck/updatecheck.go`)**:
  - When `buildid.Current().Channel == buildid.ChannelGrid`, resolve updates against the `v*-grid.*` GitHub prerelease feed on `shllai/hexokit` (via a seamable HTTP/resolver func for unit tests) rather than `shll check-updates`'s stable `hexokit` row, so a canary daemon compares its running `v*-grid.*` version against `v*-grid.*` prereleases and never prompts to downgrade/switch to stable.

### 8. Prerelease GitHub Actions Workflow & Build Scripts

- **Guard stable `.github/workflows/release.yml`**:
  - Update `on.push.tags` from `["v*"]` to:
    ```yaml
    on:
      push:
        tags:
          - "v*"
          - "!v*-grid.*"
    ```
    so pushing a `v*-grid.*` tag NEVER triggers the stable release workflow or overwrites stable `latest`.
- **Guard `scripts/release.sh`**:
  - Filter tags to plain stable `^v[0-9]+\.[0-9]+\.[0-9]+$` (matching `scripts/latest-release-tag.sh`) when computing `current` so existing `v*-grid.*` tags never corrupt stable `patch`/`minor`/`major` arithmetic. Add regression coverage in `scripts/test-release.sh`.
- **New sibling workflow `.github/workflows/release-grid.yml`**:
  - Name: `Release Grid (Canary)` (distinct from `Release`, so `.github/workflows/pages.yml`'s `workflow_run: workflows: [Release]` is never triggered by canary prereleases).
  - Triggers:
    - `push: tags: ["v*-grid.*"]`
    - `workflow_dispatch` with optional `base_version` (e.g. `4.1.0`, defaults to next minor/current stable version) or explicit `tag` input, guarded in `prepare` to `github.event_name == 'push' || github.ref == 'refs/heads/grid'`.
  - Concurrency group: `release-grid` (`cancel-in-progress: false`).
  - **`prepare` job**:
    - On `workflow_dispatch`, computes the next `v<base>-grid.<N>` tag (incrementing `<N>` over existing `v<base>-grid.*` tags, starting at `1`), tags HEAD of `grid`, and pushes the tag.
    - Extracts `tag` and `version` (`${tag#v}`), builds `app/frontend` and `app/code-bridge`, stages and uploads `embed-assets`.
    - Creates a **draft prerelease** via `softprops/action-gh-release` with `draft: true`, `prerelease: true`, `make_latest: "false"`, `generate_release_notes: true`.
  - **`build-binary` 4-way matrix** (`darwin/arm64`, `darwin/amd64`, `linux/arm64`, `linux/amd64`):
    - Compiles with:
      ```bash
      CGO_ENABLED=0 GOOS="${os}" GOARCH="${arch}" \
        go build -ldflags "-s -w -X main.version=${version} -X main.telemetryRelease=true -X hexokit/internal/buildid.rawChannel=grid" \
        -o "../../dist/${output}/hexokit-grid" ./cmd/xk
      ln -s hexokit-grid "../../dist/${output}/xk-grid"
      ```
    - Archives `hexokit-grid-${version}-${os}-${arch}.tar.gz` containing both `hexokit-grid` and symlink `xk-grid` -> `hexokit-grid`.
  - **`publish` job** (`needs: [prepare, build-binary]`):
    - Generates `checksums.txt` (`sha256sum hexokit-grid-*.tar.gz > checksums.txt`).
    - Uploads `dist/hexokit-grid-*.tar.gz` and `dist/checksums.txt` via `gh release upload --clobber`.
    - Publishes with `gh release edit "${tag}" --repo "${repo}" --draft=false --prerelease --latest=false` — guaranteeing the release is always a GitHub Prerelease and NEVER becomes `latest`.
  - **Desktop packaging jobs** (`desktop-macos`, `desktop-linux`, `desktop-windows`, `needs: prepare`):
    - Package with `pnpm exec electron-builder --config electron-builder.grid.yml --<platform> --publish never --config.extraMetadata.version="${version}" --config.extraMetadata.hexokitChannel=grid`.
    - `desktop-macos` runs the same `codesign --verify --deep --strict` hard gate on `app/desktop/release/mac*/*.app` (`HexoKit Grid.app`).
    - Uploads `*.dmg`, `*.AppImage`, `*.exe` to the prerelease via `gh release upload --clobber`.
- **Local build scripts (`scripts/build.sh`, `scripts/build-desktop.sh`)**:
  - Honor optional `HEXOKIT_CHANNEL=grid` (default `stable`): `scripts/build.sh` stamps `-X hexokit/internal/buildid.rawChannel=grid` and writes `dist/hexokit-grid` + `dist/xk-grid` symlink; `scripts/build-desktop.sh` uses `electron-builder.grid.yml` + `--config.extraMetadata.hexokitChannel=grid`. Default `HEXOKIT_CHANNEL=stable` behavior is unchanged.

## Affected Memory

- `hexokit/build-and-release`: (modify) Document `internal/buildid` `channel=grid` ldflag, `hexokit-grid`/`xk-grid` binary identity and tarball layout, `.github/workflows/release-grid.yml` prerelease pipeline, `!v*-grid.*` exclusion in `release.yml`, and `scripts/release.sh` prerelease tag filtering.
- `hexokit/configuration`: (modify) Document channel-scoped `apphome` (`hexokit-grid`), `portpolicy` `6133`/`21901` canary defaults, lock isolation, and suppression of `run-kit` legacy fallbacks/migrations on `channel=grid`.
- `hexokit/daemon-autostart`: (modify) Document channel-scoped service labels (`hexokit-grid.daemon` launchd label, `hexokit-grid.daemon-start`, and `hexokit-grid.daemon.service` systemd unit).
- `hexokit/daemon-lifecycle`: (modify) Document channel-scoped daemon socket/session (`rk-grid-daemon`) and cache log dir (`rk-grid`) enabling concurrent stable + canary daemons.
- `hexokit/desktop-shell`: (modify) Document `HexoKit Grid.app` (`ai.shll.hexokit.grid`), `electron-builder.grid.yml`, `hexokitChannel` metadata, isolated `userData`, `xk-grid` CLI resolution, `hosts.yaml` channel scoping, and `v*-grid.*` prerelease desktop updates.
- `hexokit/tailscale`: (modify) Document `hk-grid-` default hostname prefix and isolated `tsnet` state root under `hexokit-grid` for `channel=grid`.

## Impact

- **Backend Go packages**:
  - New: `app/backend/internal/buildid/` (`buildid.go`, `prerelease.go`, `buildid_test.go`)
  - Modified: `internal/apphome/`, `internal/homemigrate/`, `internal/portpolicy/` (`ports.env`, `portpolicy.go`), `internal/config/`, `internal/settings/`, `internal/tmux/` (`managedconf.go`), `internal/daemon/` (`daemon.go`, `ghhooks.go`, `autostart/launchd.go`, `autostart/launchd_start.go`, `autostart/systemd.go`), `internal/tailnet/` (`validate.go`), `internal/desktop/` (`desktop.go`, `release.go`, `installed.go`, `install.go`, `linux.go`, `integrate.go`), `internal/updatecheck/`, `internal/selfpath/`, `cmd/xk/` (`root.go`, `upgrade.go`, `desktop.go`, `shell_init.go`, `daemon_*.go`).
- **Desktop Electron shell (`app/desktop/`)**:
  - New: `app/desktop/electron-builder.grid.yml`, `app/desktop/src/channel.ts`, `app/desktop/src/channel.test.ts`
  - Modified: `app/desktop/src/hosts-yaml.ts`, `app/desktop/src/local-daemon.ts`, `app/desktop/src/main.ts` (+ unit tests).
- **CI & Build Scripts**:
  - New: `.github/workflows/release-grid.yml`
  - Modified: `.github/workflows/release.yml`, `scripts/release.sh`, `scripts/test-release.sh`, `scripts/build.sh`, `scripts/build-desktop.sh`.
- **Dependencies**: Zero new Go or npm dependencies (uses Go stdlib `net/http`, `encoding/json`, `archive/tar`, `compress/gzip`, `crypto/sha256` and existing Electron Builder).
- **Verification**: All unit tests run via `just test-backend`, `just test-release`, and `app/desktop` `node --test` well within the 5-minute Fast Feedback target (6-minute wall timeout).

## Open Questions

None — all scope items and invariants are specified in SHL-122 and existing repository conventions.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Centralize canary build identity in `app/backend/internal/buildid` using a typed closed-set `Channel` enum (`ChannelStable`, `ChannelGrid`) + `ParseChannel`, stamped at link time via `-X hexokit/internal/buildid.rawChannel=grid`. | Required by `fab/project/code-quality.md` closed-set rule and avoids circular imports since `internal/*` packages cannot import `main`. | S:90 R:85 A:95 D:90 |
| 2 | Certain | Use a sibling `.github/workflows/release-grid.yml` workflow for `v*-grid.*` tags and `workflow_dispatch` on `grid` (publishing with `--prerelease --latest=false`), and add `!v*-grid.*` to `.github/workflows/release.yml` plus stable-only tag filtering in `scripts/release.sh`. | Prevents canary tags from triggering stable releases, overwriting GitHub `latest`, firing `pages.yml` (`workflow_run: [Release]`), or breaking `scripts/release.sh` semver arithmetic. | S:90 R:90 A:95 D:90 |
| 3 | Certain | Bake desktop channel identity into packaged `package.json` via `--config.extraMetadata.hexokitChannel=grid` alongside `app/desktop/electron-builder.grid.yml` (`appId: ai.shll.hexokit.grid`, `productName: HexoKit Grid`, `artifactName: hexokit-grid-desktop-${version}-${arch}.${ext}`), automatically isolating Electron `userData`, `hosts.yaml`, Linux `.desktop`, and `xk-grid` binary resolution while disabling `Run Kit` legacy userData carry-forward/retirement. | Follows the existing `--config.extraMetadata.version` packaging convention in `build-desktop.sh`/`release.yml` and guarantees zero collision with stable `HexoKit.app`. | S:85 R:80 A:90 D:80 |
| 4 | Confident | Keep `apphome`'s existing `configRoot()` (`$HOME/.config/hexokit-grid`) and `stateRoot()` (`${XDG_STATE_HOME:-$HOME/.local/state}/hexokit-grid`) with all `run-kit`/`~/.rk`/port-3000 legacy fallbacks and migrations disabled and `LockStateHome` isolated from stable. | Preserves HexoKit's documented daemon/CLI/pane-agent config-root invariant (`apphome.go` & `hosts-yaml.ts`) while delivering full `hexokit-grid` config/state/lock isolation per SHL-122. | S:70 R:80 A:85 D:65 |
| 5 | Confident | Use `hexokit-grid.daemon` as the macOS launchd label (and `hexokit-grid.daemon-start` for on-demand start) and `hexokit-grid.daemon.service` as the Linux systemd user unit name on `channel=grid`. | Matches SHL-122's `hexokit-grid.daemon` service label specification verbatim and stays completely separate from stable `ai.shll.hexokit.daemon` and `hexokit-daemon.service`. | S:80 R:80 A:85 D:70 |
| 6 | Confident | Isolate the canary daemon tmux socket/session to `rk-grid-daemon`, cache log dir to `rk-grid`, and `gh-hooks` loopback port to `21901` (`PORTPOLICY_GH_HOOKS_GRID` in `ports.env`), while `DaemonGridDefault` is `6133` (code-server `+2` = `6135`). | Required for stable and grid daemons and all sibling sessions (`rk-jobs`, `rk-code-server`, `rk-gui`, `rk-openai-mcp`, `rk-gh-hooks`) to run concurrently on one host without collision. | S:75 R:75 A:90 D:75 |
| 7 | Confident | Use `hk-grid-` (fallback `hk-grid-host`) as the default embedded Tailscale hostname prefix on `channel=grid`, alongside isolated `<state>/hexokit-grid/tsnet` state. | Prevents MagicDNS hostname and WireGuard node-key collisions when both stable and grid run embedded Tailscale on the same host. | S:65 R:85 A:85 D:75 |
| 8 | Confident | Implement `xk-grid update` as direct SHA256-verified self-update from the latest `v*-grid.*` GitHub prerelease on `shllai/hexokit` (`hexokit-grid-<ver>-<os>-<arch>.tar.gz` + `checksums.txt`) followed by `--post-swap` side effects (daemon restart if running, desktop update leg, code-server leg), and point `internal/updatecheck` at the `v*-grid.*` prerelease feed on `channel=grid`. | Stable `shll update hexokit` and Homebrew tap target stable releases; direct GitHub prerelease resolution satisfies SHL-122's self-update requirement for both CLI and desktop without perturbing stable `shll` or Homebrew paths. | S:80 R:75 A:80 D:65 |

8 assumptions (3 certain, 5 confident, 0 tentative, 0 unresolved).
