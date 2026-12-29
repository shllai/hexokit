# Plan: Isolate HexoKit Grid Desktop userData & Single-Instance Lock

**Change**: 261229-hv2b-grid-desktop-userdata-isolation
**Intake**: `intake.md`

## Requirements

### Desktop Shell: Channel UserData & Single-Instance Isolation

#### R1: Channel Profile UserData & Display Metadata
`ChannelProfile` in `app/desktop/src/channel.ts` SHALL define `userDataDirName` (`"hexokit-desktop"` for `stable`, `"hexokit-grid-desktop"` for `grid`), `cliDisplayName` (`"xk"` for `stable`, `"xk-grid"` for `grid`), and `defaultPort` (`6123` for `stable`, `6133` for `grid`). Pure helpers `hasExplicitUserDataOverride` and `resolveUserDataIsolation` SHALL compute whether startup should isolate `app.setName` / `app.setPath("userData")` without importing `electron`.

- **GIVEN** a `stable` `ChannelProfile`
- **WHEN** `resolveUserDataIsolation(profile, appDataDir, argv, env)` is called
- **THEN** it returns `{ isolate: false }` so existing stable installs experience zero path change
- **AND** `profile.userDataDirName` is `"hexokit-desktop"`, `cliDisplayName` is `"xk"`, and `defaultPort` is `6123`

- **GIVEN** a `grid` `ChannelProfile` and no `--user-data-dir` CLI flag, no Electron `user-data-dir` switch, and no `RK_DESKTOP_USER_DATA` env override
- **WHEN** `resolveUserDataIsolation(profile, appDataDir, argv, env, false)` is called
- **THEN** it returns `{ isolate: true, appName: "HexoKit Grid", userDataPath: join(appDataDir, "hexokit-grid-desktop") }`

- **GIVEN** a `grid` `ChannelProfile` with `--user-data-dir=<dir>`, `--user-data-dir <dir>`, `hasCliSwitch: true`, or non-empty `RK_DESKTOP_USER_DATA`
- **WHEN** `resolveUserDataIsolation` is called
- **THEN** it returns `{ isolate: false }` so e2e fixtures and explicit overrides are never clobbered
- **AND** arguments after `--` are ignored by `hasExplicitUserDataOverride`

#### R2: Main-Process Pre-Lock Isolation
`app/desktop/src/main.ts` SHALL evaluate `resolveUserDataIsolation` before calling `app.requestSingleInstanceLock()`. When `isolate` is `true`, it SHALL call `app.setName(plan.appName)` followed by `app.setPath("userData", plan.userDataPath)` before `app.requestSingleInstanceLock()`.

- **GIVEN** stable `HexoKit.app` is already running and holding `SingletonLock` in `<appData>/hexokit-desktop`
- **WHEN** `HexoKit Grid.app` launches without an explicit `--user-data-dir` override
- **THEN** `HexoKit Grid.app` sets `userData` to `<appData>/hexokit-grid-desktop` before calling `app.requestSingleInstanceLock()`
- **AND** `HexoKit Grid.app` acquires its own lock and stays running side-by-side without forwarding `second-instance` to stable `HexoKit.app` or reading/writing stable's `hosts.json`/`windows.json`/`prefs.json`

- **GIVEN** the Playwright desktop e2e harness launches Electron with `--user-data-dir=<tmpDir>`
- **WHEN** `main.ts` starts on any channel
- **THEN** `app.setPath("userData", ...)` is NOT called and `app.getPath("userData")` remains `<tmpDir>`

#### R3: Packaging Belt-and-Suspenders Metadata
`.github/workflows/release-grid.yml` (all three desktop jobs: `desktop-macos`, `desktop-linux`, `desktop-windows`) and `scripts/build-desktop.sh` (`HEXOKIT_CHANNEL=grid`) SHALL pass `--config.extraMetadata.name=hexokit-grid-desktop` alongside `--config.extraMetadata.hexokitChannel=grid`. `app/desktop/electron-builder.grid.yml` SHALL document the flag in its header comment.

- **GIVEN** a Grid desktop package built via CI (`release-grid.yml`) or local `HEXOKIT_CHANNEL=grid scripts/build-desktop.sh`
- **WHEN** `electron-builder` writes the packaged `package.json`
- **THEN** `package.json` contains `"name": "hexokit-grid-desktop"` and `"hexokitChannel": "grid"` so Electron's earliest native startup resolves `hexokit-grid-desktop`

#### R4: Channel Branding & Daemon Isolation Audit
User-facing strings and preload metadata across `app/desktop/src/` SHALL derive from `DESKTOP_PROFILE` so `HexoKit Grid.app` identifies itself as `HexoKit Grid`, references `xk-grid` and port `6133`, and resolves `~/.config/hexokit-grid/hosts.yaml` without leaking `"HexoKit"`, `"xk"`, or `6123` on the Grid channel while leaving stable output unchanged.

- **GIVEN** `HexoKit Grid.app` renders `welcome.html` or dead-host recovery
- **WHEN** `welcome.ts` initializes from `window.runkitShell` and `recover:state`
- **THEN** document title, heading, tagline, URL placeholder (`:6133`), validation hint, local-daemon copy (`HexoKit Grid`, `xk-grid daemon start`), and recover headlines/details/remove confirmation all display `HexoKit Grid` / `xk-grid` / `6133`

- **GIVEN** `main.ts` invokes `runRk`, `probeDaemonStatusUncached`, daemon dialogs, `pingServer`, or `buildMenu` on channel `grid`
- **WHEN** an error, dialog, or macOS App menu renders
- **THEN** user-facing messages name `HexoKit Grid` and `xk-grid` instead of `HexoKit` and `xk`

#### R5: Automated Verification
Unit tests in `app/desktop/src/channel.test.ts`, `app/desktop/src/local-daemon.test.ts`, and `app/desktop/src/recover.test.ts` SHALL cover `ChannelProfile` new fields, `hasExplicitUserDataOverride`, `resolveUserDataIsolation` (all override forms and stable no-op), and channel-aware copy in `local-daemon.ts` and `recover.ts`. Real Electron execution SHALL verify side-by-side single-instance isolation between `stable` and `grid` sharing one `appData` root.

- **GIVEN** `just test-desktop-unit` runs after compilation
- **WHEN** all desktop unit tests execute
- **THEN** every test passes with zero failures

### Design Decisions

#### Belt-and-suspenders userData isolation (`extraMetadata.name` + pre-lock `app.setPath`)
**Decision**: Stamp `--config.extraMetadata.name=hexokit-grid-desktop` in `release-grid.yml` and `scripts/build-desktop.sh`, AND isolate `app.setName`/`app.setPath("userData", ...)` in `main.ts` before `app.requestSingleInstanceLock()` via the pure `resolveUserDataIsolation` helper in `channel.ts` (preserving `--user-data-dir` / `RK_DESKTOP_USER_DATA` overrides).
**Why**: `extraMetadata.name` ensures Chromium's earliest native startup uses `hexokit-grid-desktop` before any JS runs, while `main.ts` guarantees isolation even when running unpackaged or from a build that only sets `hexokitChannel=grid`, and keeping the decision in `channel.ts` keeps it unit-testable under plain `node --test`.
**Rejected**: Relying solely on `extraMetadata.name` (breaks unpackaged/local `hexokitChannel=grid` runs and leaves `app.getName()` as `"hexokit-grid-desktop"` instead of `"HexoKit Grid"`); unconditionally calling `app.setPath("userData", ...)` (would clobber Playwright's `--user-data-dir=<tmpDir>`).
*Introduced by*: 261229-hv2b-grid-desktop-userdata-isolation

## Tasks

### Phase 1: Core Channel & Isolation Logic

- [x] T001 Extend `ChannelProfile` with `userDataDirName`, `cliDisplayName`, and `defaultPort`, and add electron-free `hasExplicitUserDataOverride` and `resolveUserDataIsolation` helpers in `app/desktop/src/channel.ts` <!-- R1 -->

### Phase 2: Main-Process Pre-Lock Isolation & Channel Audit

- [x] T002 Wire `resolveUserDataIsolation` + `app.setName`/`app.setPath("userData", ...)` before `app.requestSingleInstanceLock()` in `app/desktop/src/main.ts`, pass channel metadata in `hostWebPreferences`, and replace remaining hardcoded `"HexoKit"` / `"xk"` strings in `main.ts` with `PRODUCT_NAME` / `DESKTOP_PROFILE.cliDisplayName` <!-- R2, R4 -->
- [x] T003 [P] Add `--config.extraMetadata.name=hexokit-grid-desktop` alongside `--config.extraMetadata.hexokitChannel=grid` in `.github/workflows/release-grid.yml` (mac, linux, win) and `scripts/build-desktop.sh`, and update the header comment in `app/desktop/electron-builder.grid.yml` <!-- R3 -->
- [x] T004 [P] Expose additive channel identity (`channel`, `productName`, `cliName`, `defaultPort`) in `app/desktop/src/preload.ts`, wire `productName` into `app/desktop/src/menu.ts`, parameterize `cliName`/`productName` defaults in `app/desktop/src/local-daemon.ts` and `app/desktop/src/recover.ts`, and update `app/desktop/src/welcome/welcome.html` + `app/desktop/src/welcome/welcome.ts` to render channel-specific branding <!-- R4 -->

### Phase 3: Tests & Verification

- [x] T005 Add unit tests in `app/desktop/src/channel.test.ts`, `app/desktop/src/local-daemon.test.ts`, and `app/desktop/src/recover.test.ts`, run `just test-desktop-unit` and `just test-release`, and verify side-by-side Electron single-instance isolation under `xvfb-run` <!-- R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `channelProfile("stable")` returns `userDataDirName: "hexokit-desktop"`, `cliDisplayName: "xk"`, `defaultPort: 6123`, and `channelProfile("grid")` returns `userDataDirName: "hexokit-grid-desktop"`, `cliDisplayName: "xk-grid"`, `defaultPort: 6133` — verified in `app/desktop/src/channel.test.ts` (`just test-desktop-unit`, 445/445 pass)
- [x] A-002 R1: `resolveUserDataIsolation` returns `{ isolate: false }` for `stable` and when `--user-data-dir`, `hasCliSwitch`, or `RK_DESKTOP_USER_DATA` is present, and returns `{ isolate: true, appName: "HexoKit Grid", userDataPath: join(appDataDir, "hexokit-grid-desktop") }` for `grid` without overrides — verified in `app/desktop/src/channel.test.ts`
- [x] A-003 R2: `app/desktop/src/main.ts` calls `app.setName` then `app.setPath("userData", ...)` before `app.requestSingleInstanceLock()` when `resolveUserDataIsolation` indicates isolation, and skips both when an override is active — verified in `app/desktop/src/main.ts` and `app/desktop/tests/e2e/grid-channel-isolation.spec.ts`
- [x] A-004 R3: `.github/workflows/release-grid.yml` (`desktop-macos`, `desktop-linux`, `desktop-windows`) and `scripts/build-desktop.sh` (`grid` branch) pass `--config.extraMetadata.name=hexokit-grid-desktop` alongside `--config.extraMetadata.hexokitChannel=grid` — verified in diff and `bash -n scripts/build-desktop.sh`
- [x] A-005 R4: `preload.ts`, `menu.ts`, `local-daemon.ts`, `recover.ts`, `welcome.html`, `welcome.ts`, and `main.ts` derive user-facing product name, CLI name, and default port from `DESKTOP_PROFILE` with zero channel leakage on Grid and unchanged output on stable — verified in `local-daemon.test.ts`, `recover.test.ts`, and `grid-channel-isolation.spec.ts`

### Behavioral Correctness

- [x] A-006 R2: Launching stable and Grid Electron instances sharing the same `XDG_CONFIG_HOME` / `appData` keeps both processes alive simultaneously with separate `userData` directories (`hexokit-desktop` vs `hexokit-grid-desktop`) and separate `SingletonLock` files — verified in `just test-desktop-e2e grid-channel-isolation` (2/2 pass)

### Scenario Coverage

- [x] A-007 R5: `app/desktop/src/channel.test.ts`, `app/desktop/src/local-daemon.test.ts`, and `app/desktop/src/recover.test.ts` cover all R1/R4 scenarios and `just test-desktop-unit` passes completely — 445/445 unit tests + 19/19 desktop e2e tests (`grid-channel-isolation`, `dead-host-recovery`, `hosts-yaml-sync`) + `just test-release` pass

### Edge Cases & Error Handling

- [x] A-008 R1: `hasExplicitUserDataOverride` handles `--user-data-dir=/path`, `--user-data-dir /path`, arguments after `--` terminator (ignored), and whitespace-only `RK_DESKTOP_USER_DATA` (ignored) — verified in `app/desktop/src/channel.test.ts`

### Code Quality

- [x] A-009 Pattern consistency: Pure channel/isolation helpers remain electron-free with zero runtime deps and follow existing `app/desktop/src/` conventions (`node:test`, strict TypeScript narrowing, no `as` casts in `welcome.ts`) — verified across diff
- [x] A-010 No unnecessary duplication: Channel identity values (`userDataDirName`, `cliDisplayName`, `defaultPort`, `productName`) are defined once in `app/desktop/src/channel.ts` and plumbed outward — verified across diff

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)

## Deletion Candidates

- None — this change adds channel isolation and branding parameterization without making existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Call `app.setName()` before `app.setPath("userData", ...)` before `app.requestSingleInstanceLock()` | Prevents Electron's `setName` from overwriting the explicit `hexokit-grid-desktop` userData directory and guarantees `SingletonLock` lands in the isolated directory | S:95 R:95 A:95 D:95 |
| 2 | Confident | Pass `hasCliSwitch` (`app.commandLine.hasSwitch("user-data-dir")`) into `resolveUserDataIsolation` alongside `process.argv` and `process.env` | Belt-and-suspenders guard against Electron switch normalization while keeping the helper electron-free and fully unit-testable | S:85 R:95 A:90 D:90 |

2 assumptions (1 certain, 1 confident, 0 tentative).
