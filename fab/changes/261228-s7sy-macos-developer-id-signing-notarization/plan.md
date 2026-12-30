# Plan: Conditional macOS Developer ID Signing & Notarization

**Change**: 261228-s7sy-macos-developer-id-signing-notarization
**Intake**: `intake.md`

## Requirements

### Desktop Packaging: Hardened Runtime Entitlements

#### R1: Minimal Electron 45 Hardened Runtime Entitlements
`app/desktop/build/entitlements.mac.plist` SHALL exist as a valid Apple XML property list declaring exactly the three minimal Electron 45 Hardened Runtime entitlements (`com.apple.security.cs.allow-jit`, `com.apple.security.cs.allow-unsigned-executable-memory`, and `com.apple.security.cs.disable-library-validation`, all `<true/>`). It MUST NOT declare `com.apple.security.app-sandbox`, `com.apple.security.cs.allow-dyld-environment-variables`, `com.apple.security.cs.disable-executable-page-protection`, or any `com.apple.security.device.*` entitlement.

- **GIVEN** the packaged HexoKit Desktop macOS bundle (`electron@45.7.0`, `npmRebuild: false`, no native `.node` addons)
- **WHEN** `electron-builder` signs `HexoKit.app` and its helper bundles with Hardened Runtime enabled
- **THEN** both `mac.entitlements` and `mac.entitlementsInherit` resolve to `build/entitlements.mac.plist` with only the three required V8/Chromium entitlements enabled
- **AND** no sandbox or unnecessary device/dyld entitlements are granted.

### Desktop Packaging: Conditional Signing & Notarization Config

#### R2: Developer ID Signing, Hardened Runtime, and Notarization in `electron-builder.yml`
`app/desktop/electron-builder.yml` SHALL remove `mac.identity: null`, keep `appId: ai.shll.run-kit` and `productName: HexoKit` unchanged, and configure `mac.hardenedRuntime: true`, `mac.gatekeeperAssess: false`, `mac.entitlements: build/entitlements.mac.plist`, `mac.entitlementsInherit: build/entitlements.mac.plist`, `mac.notarize: true`, and `dmg.sign: true`. Windows and Linux packaging targets MUST remain unchanged.

- **GIVEN** `app/desktop/electron-builder.yml`
- **WHEN** `electron-builder --mac` runs with Developer ID credentials (`CSC_LINK`, `CSC_KEY_PASSWORD`) and Apple notarization credentials set in the environment
- **THEN** `electron-builder` signs `HexoKit.app` with `Developer ID Application` + Hardened Runtime + `build/entitlements.mac.plist`, notarizes and staples the `.app` via bundled `@electron/notarize`, and signs the `.dmg` container
- **AND** the bundle identifier remains `ai.shll.run-kit` so the Designated Requirement preserves TCC grants across updates.

#### R3: Conditional Ad-Hoc Signing Fallback in `after-pack.js`
`app/desktop/after-pack.js` SHALL return immediately without invoking `codesign` when `context.electronPlatformName !== "darwin"` OR when `process.env.CSC_LINK` is a non-empty (non-whitespace) string. When `context.electronPlatformName === "darwin"` and `CSC_LINK` is unset, empty, or whitespace-only, `after-pack.js` SHALL invoke `codesign --force --deep --sign - <appPath>` on the packed `.app`.

- **GIVEN** a macOS pack with `CSC_LINK` set (signed release build)
- **WHEN** `electron-builder` invokes `afterPack`
- **THEN** `after-pack.js` does not run `codesign`, leaving signing to `electron-builder`'s Developer ID signing pass.

- **GIVEN** a macOS pack with `CSC_LINK` unset, empty, or whitespace-only (local build or fork CI)
- **WHEN** `electron-builder` invokes `afterPack`
- **THEN** `after-pack.js` runs `codesign --force --deep --sign - <appPath>` so arm64 macOS can launch the bundle and `codesign --verify --deep --strict` passes.

- **GIVEN** a Windows or Linux pack
- **WHEN** `electron-builder` invokes `afterPack`
- **THEN** `after-pack.js` returns immediately without invoking `codesign`.

#### R4: Deterministic Local macOS Fallback in `scripts/build-desktop.sh`
`scripts/build-desktop.sh` SHALL default `CSC_IDENTITY_AUTO_DISCOVERY` to `"false"` and pass unsigned-build config overrides (`--config.mac.notarize=false`, and `--config.dmg.sign=false` if required by `dmg-builder`) when building for `mac` without `CSC_LINK` set, so local developer builds remain deterministic ad-hoc builds without accidentally using personal Keychain certificates or failing on missing Apple notarization credentials. When `CSC_LINK` is explicitly set, `scripts/build-desktop.sh` SHALL let `electron-builder` execute the full Developer ID signing and notarization path.

- **GIVEN** a developer running `just build-desktop mac` locally without `CSC_LINK` set
- **WHEN** `scripts/build-desktop.sh` invokes `electron-builder --mac`
- **THEN** `CSC_IDENTITY_AUTO_DISCOVERY` defaults to `false`, notarization is disabled via CLI config override, and `after-pack.js` applies a clean ad-hoc signature.

### Release CI: Conditional Signing, DMG Notarization, and Verification Gates

#### R5: Conditional Signed + Notarized + Stapled Pipeline in `.github/workflows/release.yml`
The `desktop-macos` job in `.github/workflows/release.yml` SHALL detect signing credentials via a dedicated step (`id: signing`) and branch cleanly between signed and ad-hoc paths:

1. **Uncredentialed fallback (`CSC_LINK` empty):** emit `signed=false`; run `electron-builder --mac` with `CSC_IDENTITY_AUTO_DISCOVERY: "false"` and `--config.mac.notarize=false` (plus `--config.dmg.sign=false` if required by `dmg-builder`); verify every `app/desktop/release/mac*/*.app` with `codesign --verify --deep --strict` and `codesign -dv` (failing if zero `.app` bundles match).
2. **Partial credentials fail-closed (`CSC_LINK` non-empty):** fail fast with an explicit error if `CSC_KEY_PASSWORD` is empty OR if neither a complete App Store Connect API key triple (`APPLE_API_KEY_BASE64`, `APPLE_API_KEY_ID`, `APPLE_API_ISSUER`) nor a complete Apple ID fallback triple (`APPLE_ID`, `APPLE_APP_SPECIFIC_PASSWORD`, `APPLE_TEAM_ID`) is present.
3. **Signed + notarized build (`CSC_LINK` non-empty with valid credentials):**
   - When using the App Store Connect API key path, decode `APPLE_API_KEY_BASE64` to `"$RUNNER_TEMP/AuthKey.p8"` with mode `0600`, pass `APPLE_API_KEY` as that file path (not raw PEM), and remove the file in an `if: always()` cleanup step.
   - Run `electron-builder --mac --publish never --config.extraMetadata.version=... --config.forceCodeSigning=true` without `CSC_IDENTITY_AUTO_DISCOVERY=false`.
   - Post-build, submit every `app/desktop/release/*.dmg` to `xcrun notarytool submit "$dmg" ... --wait` and staple it via `xcrun stapler staple "$dmg"` (failing if zero `.dmg` files match).
   - Run strict verification gates over every `app/desktop/release/mac*/*.app` (`codesign --verify --deep --strict --verbose=2`, `codesign -dv --verbose=4` asserting `Authority=Developer ID Application`, Hardened Runtime `runtime` flag, and `TeamIdentifier=${APPLE_TEAM_ID}` when `APPLE_TEAM_ID` is set, `spctl --assess --type execute --verbose=4`, and `xcrun stapler validate`) and every `app/desktop/release/*.dmg` (`codesign --verify --verbose=2` and `xcrun stapler validate`).

- **GIVEN** a release workflow run on a repository with `CSC_LINK`, `CSC_KEY_PASSWORD`, and App Store Connect API key (or Apple ID fallback) secrets configured
- **WHEN** `desktop-macos` executes
- **THEN** it decodes the `.p8` key to a `0600` temp file, builds with `--config.forceCodeSigning=true`, notarizes and staples each `.dmg`, passes `codesign`, `spctl`, and `xcrun stapler validate` on both `.app` and `.dmg`, cleans up the `.p8` file even on failure, and uploads `app/desktop/release/*.dmg`.

- **GIVEN** a release workflow run on a fork or repo without `CSC_LINK`
- **WHEN** `desktop-macos` executes
- **THEN** it skips Developer ID signing and notarization, builds with `CSC_IDENTITY_AUTO_DISCOVERY=false` and ad-hoc signing via `after-pack.js`, passes `codesign --verify --deep --strict`, and uploads `app/desktop/release/*.dmg`.

- **GIVEN** a release workflow run where `CSC_LINK` is set but `CSC_KEY_PASSWORD` or notarization secrets are missing
- **WHEN** the credential-detection step executes
- **THEN** the job fails fast with a diagnostic error before running `electron-builder`.

### Non-Goals

- **Mac App Store (`mas`) sandboxed flavor** — explicitly excluded by `SHL-117` (`AS2`) outcome ("Direct Developer ID + Notarized DMG only") and tracked separately in Backlog (`SHL-121`).
- **Windows Authenticode signing and Linux signing** — out of scope; `desktop-windows` and `desktop-linux` remain untouched.
- **Hardware macOS TCC upgrade verification** — deferred to downstream gate `SHL-119` (`AS4`) on real macOS hardware after a signed release is cut.

### Design Decisions

#### Conditional Developer ID signing with ad-hoc fallback instead of unconditional signing
**Decision**: Enable Hardened Runtime, `entitlements.mac.plist`, `mac.notarize: true`, and `dmg.sign: true` in `electron-builder.yml`, gate `after-pack.js`'s ad-hoc `codesign` on `!process.env.CSC_LINK`, default `scripts/build-desktop.sh` to ad-hoc when `CSC_LINK` is unset, and branch `desktop-macos` in `release.yml` on secret presence with fail-closed validation for partial secrets.
**Why**: Official releases need Developer ID + notarization + stapling to stop Gatekeeper blocks and preserve macOS TCC grants across updates (shifting the Designated Requirement off per-build CDHash onto `ai.shll.run-kit` + Team ID), while local builds and forks without Apple secrets must still produce launchable arm64 ad-hoc-signed DMGs. Failing closed when `CSC_LINK` is present without notarization credentials prevents accidentally releasing a signed-but-unnotarized DMG.
**Rejected**: Unconditional `forceCodeSigning: true` in `electron-builder.yml` (breaks `just build-desktop mac` and fork CI runs); allowing signed-without-notarization fallback (still triggers Gatekeeper quarantine failures on macOS).
*Introduced by*: 261228-s7sy-macos-developer-id-signing-notarization

#### Post-build DMG notarization and stapling in CI
**Decision**: Keep `electron-builder`'s built-in `.app` notarization (`mac.notarize: true`) and add an explicit `xcrun notarytool submit --wait` + `xcrun stapler staple` loop over `app/desktop/release/*.dmg` in `release.yml`.
**Why**: `electron-builder@26.18.0` notarizes and staples the `.app` bundle before DMG assembly, but `dmg-builder@26.18.0` does not notarize or staple the outer `.dmg` container; stapling the `.dmg` ensures offline mounts pass Gatekeeper assessment (`spctl` / `stapler validate`).
**Rejected**: Skipping DMG notarization and relying solely on the inner `.app` ticket (fails `xcrun stapler validate` on the `.dmg` and degrades offline Gatekeeper checks); adding a custom `afterAllArtifactBuild` JS script duplicating Apple auth logic already held cleanly in the workflow step.
*Introduced by*: 261228-s7sy-macos-developer-id-signing-notarization

## Tasks

### Phase 1: Setup & Entitlements

- [x] T001 [P] Create `app/desktop/build/entitlements.mac.plist` with the three minimal Electron 45 Hardened Runtime entitlements (`allow-jit`, `allow-unsigned-executable-memory`, `disable-library-validation`) <!-- R1 -->

### Phase 2: Core Implementation

- [x] T002 Inspect `app-builder-lib@26.18.0` / `dmg-builder@26.18.0` unsigned-build handling (`mac.notarize` and `dmg.sign`), then update `app/desktop/electron-builder.yml` (remove `mac.identity: null`, add Hardened Runtime, entitlements, `notarize: true`, `dmg.sign: true`) and `app/desktop/after-pack.js` (guard ad-hoc signing on `darwin` + empty `CSC_LINK`, with testable exported helper) <!-- R2, R3 -->
- [x] T003 [P] Update `scripts/build-desktop.sh` so local macOS builds without `CSC_LINK` default `CSC_IDENTITY_AUTO_DISCOVERY=false` and pass unsigned-build config overrides (`--config.mac.notarize=false` and `--config.dmg.sign=false` as verified in T002) <!-- R4 -->
- [x] T004 Update `.github/workflows/release.yml` (`desktop-macos` job) with credential detection (API key primary + Apple ID fallback, fail-closed on partial secrets, `0600` `$RUNNER_TEMP/AuthKey.p8` decode + `if: always()` cleanup), conditional signed vs ad-hoc build steps, post-build `.dmg` `notarytool` + `stapler` step, and conditional `codesign`/`spctl`/`stapler` verification gates <!-- R5 -->

### Phase 3: Verification & Tests

- [x] T005 Add unit tests in `app/desktop/src/signing-config.test.ts` validating `after-pack.js` conditional logic, `app/desktop/build/entitlements.mac.plist` XML/keys, `app/desktop/electron-builder.yml` keys, and `scripts/build-desktop.sh` fallback flags; run `just test-desktop-unit` and workflow lint / YAML validation on `.github/workflows/release.yml` <!-- R1, R2, R3, R4, R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `app/desktop/build/entitlements.mac.plist` exists, parses as valid XML plist, enables only `com.apple.security.cs.allow-jit`, `com.apple.security.cs.allow-unsigned-executable-memory`, and `com.apple.security.cs.disable-library-validation`, and omits `app-sandbox`, `allow-dyld-environment-variables`, `disable-executable-page-protection`, and `device.*`.
- [x] A-002 R2: `app/desktop/electron-builder.yml` omits `mac.identity: null`, retains `appId: ai.shll.run-kit` and `productName: HexoKit`, configures `mac.hardenedRuntime: true`, `mac.gatekeeperAssess: false`, `mac.entitlements: build/entitlements.mac.plist`, `mac.entitlementsInherit: build/entitlements.mac.plist`, `mac.notarize: true`, and `dmg.sign: true`, and leaves `win` and `linux` blocks unchanged.
- [x] A-003 R3: `app/desktop/after-pack.js` skips `codesign` on non-darwin platforms and on darwin when `CSC_LINK` is non-empty, and executes `codesign --force --deep --sign - <appPath>` on darwin when `CSC_LINK` is unset, empty, or whitespace-only.
- [x] A-004 R4: `scripts/build-desktop.sh` defaults `CSC_IDENTITY_AUTO_DISCOVERY=false` and disables notarization (and DMG signing if needed by `dmg-builder`) on macOS when `CSC_LINK` is unset, while preserving full signing when `CSC_LINK` is explicitly supplied.
- [x] A-005 R5: `.github/workflows/release.yml` (`desktop-macos` job) conditionally executes Developer ID signing (`--config.forceCodeSigning=true`), post-build `.dmg` notarization + stapling (`xcrun notarytool submit --wait` + `xcrun stapler staple`), and strict verification (`codesign --verify --deep --strict`, `Developer ID Application` authority + `runtime` flag + optional `TeamIdentifier`, `spctl --assess --type execute`, `xcrun stapler validate` on `.app` and `.dmg`) when signing secrets are present, and falls back to ad-hoc signing + `codesign --verify --deep --strict` when `CSC_LINK` is absent.

### Behavioral Correctness

- [x] A-006 R2: No new packages are added to `app/desktop/package.json` or `app/desktop/pnpm-lock.yaml` (`@electron/osx-sign` and `@electron/notarize` come from `electron-builder@26.18.0`).
- [x] A-007 R5: Other jobs in `.github/workflows/release.yml` (`prepare`, `build-binary`, `publish`, `desktop-linux`, `desktop-windows`) remain unmodified.

### Scenario Coverage

- [x] A-008 R1: Automated tests in `app/desktop/src/signing-config.test.ts` pass via `just test-desktop-unit`, covering `after-pack.js` (darwin/non-darwin × `CSC_LINK` unset/empty/whitespace/set), `entitlements.mac.plist`, and `electron-builder.yml`.
- [x] A-009 R5: `.github/workflows/release.yml` passes YAML parsing and workflow lint validation (`actionlint` / shellcheck where available) with zero errors.

### Edge Cases & Error Handling

- [x] A-010 R5: In `.github/workflows/release.yml`, setting `CSC_LINK` without `CSC_KEY_PASSWORD` or without a complete notarization credential set (API key triple or Apple ID triple) fails fast before `electron-builder` runs, and verification/notarization loops guard against unmatched globs (`nullglob` + non-zero count assertion).

### Code Quality

- [x] A-011 Pattern consistency: `after-pack.js`, `signing-config.test.ts`, `scripts/build-desktop.sh`, and `.github/workflows/release.yml` follow existing repository conventions (CommonJS hook in `app/desktop/`, electron-free `node:test` tests excluded from packaging via `!dist/**/*.test.js`, no `exec()` shell strings, concise non-narrating comments).

### Security

- [x] A-012 R5: `APPLE_API_KEY_BASE64` is decoded to `"$RUNNER_TEMP/AuthKey.p8"` with `chmod 600` (never written into the workspace or printed to logs), passed to `@electron/notarize` and `notarytool` as a file path, and removed in an `if: always()` cleanup step.

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Place unit tests in `app/desktop/src/signing-config.test.ts` so `pnpm test` (`node --test "dist/**/*.test.js"`) runs them automatically and `electron-builder`'s `!dist/**/*.test.js` excludes them from packaged apps | Follows the established `app/desktop/src/*.test.ts` pattern (`hosts.test.ts`, `window-open.test.ts`, etc.) with zero new test runner configuration | S:90 R:95 A:95 D:95 |
| 2 | Confident | Guard all `.app` and `.dmg` shell loops in `desktop-macos` with `shopt -s nullglob` and a non-empty array assertion so an empty build directory fails the gate loudly instead of passing a literal glob string to `codesign`/`notarytool`/`stapler` | Standard bash safety hardening in CI verification gates; zero behavioral cost on valid builds | S:70 R:95 A:90 D:85 |
| 3 | Confident | Pass `--config.dmg.sign=false` alongside `--config.mac.notarize=false` on unsigned builds only if `dmg-builder@26.18.0` requires it (verified in T002 by inspecting installed `node_modules/dmg-builder`) | Ensures the local/fork fallback is verified against the exact locked `26.18.0` code rather than guessed | S:75 R:90 A:85 D:80 |

3 assumptions (1 certain, 2 confident, 0 tentative).
