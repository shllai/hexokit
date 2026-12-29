# Intake: Isolate HexoKit Grid Desktop userData & Single-Instance Lock

**Change**: 261229-hv2b-grid-desktop-userdata-isolation
**Created**: 2026-12-29

## Origin

> Fix the bug where clicking HexoKit Grid.app opens another window of stable HexoKit.app instead of launching HexoKit Grid.app (PR MUST target base branch `grid`, NOT `main`).
>
> Root cause verified in code: Electron derives `app.getName()` and `app.getPath("userData")` from `package.json` `"name"` (`"hexokit-desktop"`), NOT from electron-builder's `productName` (`"HexoKit Grid"`) or `appId` (`"ai.shll.hexokit.grid"`). Because neither `.github/workflows/release-grid.yml` / `scripts/build-desktop.sh` (`extraMetadata.name`) nor `app/desktop/src/main.ts` (`app.setPath("userData", ...)`) changes `userData` for `channel === "grid"`, both `HexoKit.app` and `HexoKit Grid.app` collide on `~/Library/Application Support/hexokit-desktop` (`SingletonLock`). Clicking `HexoKit Grid.app` while `HexoKit.app` is running fails `requestSingleInstanceLock()`, forwards `second-instance` to stable `HexoKit.app`, and quits immediately. Even when stable is not running, Grid shares and can corrupt stable's `hosts.json`/`windows.json`/`prefs.json`.

Initiated via `/fab-proceed` with verified root cause, exact five-part fix specification, and explicit `grid` base branch constraint.

## Why

1. **Broken side-by-side canary launch**: Canary desktop builds (`HexoKit Grid.app` on macOS, `hexokit-grid-desktop` AppImage on Linux, NSIS installer on Windows) were supposed to run side-by-side with stable `HexoKit.app` (like VS Code Insiders). Because Electron keys `app.getPath("userData")` on `package.json` `"name"` (`"hexokit-desktop"`), both apps resolve the identical `userData` directory (`~/Library/Application Support/hexokit-desktop` on macOS, `~/.config/hexokit-desktop` on Linux, `%APPDATA%/hexokit-desktop` on Windows) and contend for the same Chromium `SingletonLock`.
2. **Silent cross-channel hijacking & store corruption**: When stable `HexoKit.app` is open, clicking `HexoKit Grid.app` fails `app.requestSingleInstanceLock()`, triggers `second-instance` inside the stable process (opening a duplicate stable window), and immediately quits Grid. When stable is closed, Grid reads and mutates stable's `hosts.json`, `windows.json`, and `prefs.json`.
3. **Channel identity leakage in shell UI/copy**: Several user-facing strings in `welcome.html`, `welcome.ts`, `recover.ts`, `local-daemon.ts`, `menu.ts`, and `main.ts` still hardcode `"HexoKit"`, `"xk"`, and port `6123` instead of deriving from `ChannelProfile` (`"HexoKit Grid"`, `"xk-grid"`, `6133`).
4. **Why belt-and-suspenders isolation**: Stamping `--config.extraMetadata.name=hexokit-grid-desktop` in packaging ensures Chromium's earliest native startup (before JS runs) uses `hexokit-grid-desktop`, while calling `app.setName(profile.productName)` and `app.setPath("userData", join(app.getPath("appData"), profile.userDataDirName))` in `main.ts` before `app.requestSingleInstanceLock()` guarantees isolation even in unpackaged/local builds — while preserving `--user-data-dir` / `RK_DESKTOP_USER_DATA` overrides used by Playwright e2e and demo tests.

## What Changes

### 1. Channel Profile & Pure UserData Isolation Helper (`app/desktop/src/channel.ts`)

Extend `ChannelProfile` with channel-specific runtime identity fields:

| Field | `stable` | `grid` |
|-------|----------|--------|
| `userDataDirName` | `"hexokit-desktop"` | `"hexokit-grid-desktop"` |
| `cliDisplayName` | `"xk"` | `"xk-grid"` |
| `defaultPort` | `6123` | `6133` |

Add electron-free pure helpers in `app/desktop/src/channel.ts`:

- `hasExplicitUserDataOverride(argv: readonly string[], env?: NodeJS.ProcessEnv): boolean` — returns `true` if `env.RK_DESKTOP_USER_DATA` is non-empty after `.trim()` OR `argv` (stopping at `--`) contains `--user-data-dir` or `--user-data-dir=...`.
- `resolveUserDataIsolation(profile: ChannelProfile, appDataDir: string, argv: readonly string[], env?: NodeJS.ProcessEnv, hasCliSwitch?: boolean): UserDataIsolationPlan` — returns `{ isolate: false }` for `profile.channel === "stable"` (zero change for existing stable installs) or when `hasCliSwitch === true` or `hasExplicitUserDataOverride(argv, env)` is `true`; otherwise returns `{ isolate: true, appName: profile.productName, userDataPath: join(appDataDir, profile.userDataDirName) }`.

### 2. Main-Process Pre-Lock Isolation (`app/desktop/src/main.ts`)

Execute BEFORE `app.requestSingleInstanceLock()`:

```ts
const userDataIsolation = resolveUserDataIsolation(
  DESKTOP_PROFILE,
  app.getPath("appData"),
  process.argv,
  process.env,
  app.commandLine.hasSwitch("user-data-dir"),
);
if (userDataIsolation.isolate) {
  app.setName(userDataIsolation.appName);
  app.setPath("userData", userDataIsolation.userDataPath);
}
```

Order invariant: `app.setName()` runs BEFORE `app.setPath("userData", ...)` so Electron never resets `userData` to `<appData>/<productName>`, and both run BEFORE `app.requestSingleInstanceLock()` so Chromium creates `SingletonLock` inside `<appData>/hexokit-grid-desktop`. Explicit `--user-data-dir` (used by `tests/e2e/_shell.ts`) and `RK_DESKTOP_USER_DATA` overrides are preserved untouched.

### 3. Packaging Metadata Belt-and-Suspenders (`.github/workflows/release-grid.yml`, `scripts/build-desktop.sh`, `app/desktop/electron-builder.grid.yml`)

Pass `--config.extraMetadata.name=hexokit-grid-desktop` alongside `--config.extraMetadata.hexokitChannel=grid`:
- `.github/workflows/release-grid.yml`: all three desktop jobs (`desktop-macos`, `desktop-linux`, `desktop-windows`).
- `scripts/build-desktop.sh`: the `grid)` branch of `HEXOKIT_CHANNEL`.
- `app/desktop/electron-builder.grid.yml`: update the header comment to document `--config.extraMetadata.name=hexokit-grid-desktop`.

### 4. Channel Leakage Audit & Cleanup (`app/desktop/src/`)

Eliminate hardcoded `"HexoKit"`, `"xk"`, and `6123` channel leakage across the shell so `HexoKit Grid.app` cleanly identifies itself as `HexoKit Grid` and references `xk-grid` / `6133` / `~/.config/hexokit-grid/hosts.yaml`:

- **`preload.ts` + `main.ts` (`hostWebPreferences`)**: Pass `--runkit-shell-channel=${DESKTOP_PROFILE.channel}`, `--runkit-shell-product=${DESKTOP_PROFILE.productName}`, `--runkit-shell-cli=${DESKTOP_PROFILE.cliDisplayName}`, and `--runkit-shell-port=${DESKTOP_PROFILE.defaultPort}` via `additionalArguments` and expose additive `channel`, `productName`, `cliName`, `defaultPort` properties on `window.runkitShell` (defaulting to `"stable"`, `"HexoKit"`, `"xk"`, `6123` when absent).
- **`welcome/welcome.html` & `welcome/welcome.ts`**: Read `productName`, `cliName`, and `defaultPort` from `window.runkitShell` (with stable defaults) and apply them to `document.title`, `#welcome-title`, `#tagline` product span, `#url` placeholder (`http://100.101.2.3:${defaultPort}`), local-daemon stopped/wedged detail copy (`${productName}`, `${cliName} daemon start`), URL validation error example (`http://host:${defaultPort}`), bridge-unavailable message, and recover remove-confirmation question.
- **`menu.ts`**: Accept optional `productName` parameter in `buildMenu` (default `app.name`) so macOS App menu label always uses `DESKTOP_PROFILE.productName`.
- **`local-daemon.ts`**: Accept optional `cliName = "xk"` and `productName = "HexoKit"` parameters in `rkTimeoutMessage` and `rkInvocationErrorMessage` (updating `userFacingRkCommand` and `sanitizeRkFailureText`), and pass `DESKTOP_PROFILE.cliDisplayName` + `PRODUCT_NAME` from `main.ts` `runRk`.
- **`recover.ts`**: Accept optional `productName = "HexoKit"` parameter in `recoverCopy` so stopped/stale-port/wedged/not-installed copy names `HexoKit Grid` on Grid builds; pass `PRODUCT_NAME` from `main.ts`.
- **`main.ts` dialogs & errors**: Replace remaining hardcoded `"HexoKit"` / `"xk"` user-facing messages (`pingServer`, `probeDaemonStatusUncached`, `showWedgedDaemonDialog`, `startAndConnectLocal`, `restartAndConnectLocal`, `confirmAndStopDaemon`) with `PRODUCT_NAME` / `DESKTOP_PROFILE.cliDisplayName`.
- **`hosts-yaml.ts`**: Confirm all `main.ts` call sites go through `resolveHostsYamlPath()` parameterized by `DESKTOP_PROFILE.configHomeName` (`"hexokit-grid"`) and `DESKTOP_PROFILE.useLegacyFallback` (`false`).

### 5. Unit Tests, Verification & PR Target (`grid`)

- Add unit tests in `app/desktop/src/channel.test.ts` covering `userDataDirName`, `cliDisplayName`, `defaultPort`, `hasExplicitUserDataOverride`, and `resolveUserDataIsolation` (stable no-op, grid isolation path, `--user-data-dir=...`, `--user-data-dir <path>`, `--` terminator, `RK_DESKTOP_USER_DATA`, and `hasCliSwitch`).
- Add channel-aware copy unit tests in `app/desktop/src/local-daemon.test.ts` and `app/desktop/src/recover.test.ts`.
- Run `just test-desktop-unit`, desktop Electron e2e verification (including side-by-side single-instance isolation verification), and `just test-release` / relevant checks.
- Target base branch `grid` (`fab status set-base-branch <id> grid`, PR `--base grid`).

## Affected Memory

- `hexokit/desktop-shell`: (modify) Document `ChannelProfile.userDataDirName` / `cliDisplayName` / `defaultPort`, pre-lock `resolveUserDataIsolation` + `app.setName`/`app.setPath("userData")` with `--user-data-dir`/`RK_DESKTOP_USER_DATA` override preservation, `runkitShell` channel metadata, and channel-aware welcome/recover/local-daemon/menu copy.
- `hexokit/build-and-release`: (modify) Document `--config.extraMetadata.name=hexokit-grid-desktop` alongside `--config.extraMetadata.hexokitChannel=grid` in `release-grid.yml` and `scripts/build-desktop.sh`.

## Impact

- `app/desktop/src/channel.ts`, `app/desktop/src/channel.test.ts`
- `app/desktop/src/main.ts`
- `app/desktop/src/preload.ts`
- `app/desktop/src/menu.ts`
- `app/desktop/src/local-daemon.ts`, `app/desktop/src/local-daemon.test.ts`
- `app/desktop/src/recover.ts`, `app/desktop/src/recover.test.ts`
- `app/desktop/src/welcome/welcome.html`, `app/desktop/src/welcome/welcome.ts`
- `app/desktop/electron-builder.grid.yml`
- `.github/workflows/release-grid.yml`
- `scripts/build-desktop.sh`
- `docs/memory/hexokit/desktop-shell.md`, `docs/memory/hexokit/build-and-release.md`

## Open Questions

None.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | PR and change base branch is `grid`, not `main` | Explicit user requirement: "(PR MUST target base branch `grid`, NOT `main`)" | S:100 R:95 A:100 D:100 |
| 2 | Certain | Use `userDataDirName` `"hexokit-desktop"` for `stable` and `"hexokit-grid-desktop"` for `grid` | Explicit user specification preserving zero change for existing stable installs and matching `--config.extraMetadata.name=hexokit-grid-desktop` | S:100 R:90 A:100 D:100 |
| 3 | Certain | Preserve explicit `--user-data-dir` (CLI switch/argv) and `RK_DESKTOP_USER_DATA` overrides by skipping `app.setPath("userData", ...)` | Explicit user requirement; verified `app/desktop/tests/e2e/_shell.ts` passes `--user-data-dir=<configHome>` | S:95 R:95 A:95 D:95 |
| 4 | Confident | Expose additive `channel`, `productName`, `cliName`, `defaultPort` on `window.runkitShell` via `additionalArguments` so `welcome.ts` renders Grid branding without breaking older SPAs | Matches existing `--runkit-shell-version=` sandboxed preload pattern; `app/frontend/src/lib/shell.ts` validates only `version` and `platform` | S:85 R:90 A:90 D:85 |
| 5 | Confident | Keep `hosts-yaml.ts` generic URL validation hint (`http://host:6123`) unchanged and parameterize `local-daemon.ts` / `recover.ts` with backward-compatible default parameters (`"xk"`, `"HexoKit"`) | Avoids breaking existing `hosts-yaml.test.ts`, `local-daemon.test.ts`, and `recover.test.ts` call sites while ensuring all Grid UI/dialog/error strings render `HexoKit Grid` / `xk-grid` / `6133` | S:80 R:95 A:90 D:85 |

5 assumptions (3 certain, 2 confident, 0 tentative, 0 unresolved).
