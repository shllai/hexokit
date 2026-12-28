# Intake: Conditional macOS Developer ID Signing & Notarization

**Change**: 261228-s7sy-macos-developer-id-signing-notarization
**Created**: 2026-12-28

## Origin

Initiated from Linear Plan Machine issue **SHL-118** (`AS3 · Implement conditional Developer ID signing & notarization in release.yml`) under plan **Apple Developer Signing & macOS Distribution (`206edf048364`)** (Policy: `authority: build`, `merge_mode: merge-auto`, `1 scoped PR` referencing `SHL-118` and `Closes SHL-118`).

> Implement conditional Developer ID code signing, Apple notarization, and stapling for HexoKit Desktop macOS DMGs per `AS1`'s verified recipe.
>
> **Scope**
> - Add `app/desktop/build/entitlements.mac.plist` with minimal Electron 45 Hardened Runtime entitlements.
> - Update `app/desktop/electron-builder.yml` and `app/desktop/after-pack.js` so Developer ID signing + notarization + stapling run when signing secrets are present, and clean ad-hoc signing (`codesign --force --deep --sign -`) remains the automatic fallback for local builds and forks without secrets.
> - Update `.github/workflows/release.yml` (`desktop-macos` job) to pass the Developer ID and App Store Connect API key secrets conditionally and run verification gates (`codesign --verify --deep --strict`, `spctl --assess --type execute --verbose` when signed, `xcrun stapler validate` on the notarized `.app`/`.dmg`).
> - Update `docs/memory/hexokit/build-and-release.md` and `docs/memory/hexokit/desktop-shell.md` to reflect conditional Developer ID signing + notarization.

**Upstream results incorporated:**
- **SHL-116 (AS1 — research, Done):** Audited `electron@45.7.0` and `electron-builder@26.18.0` (which already bundles `@electron/osx-sign@1.3.3` and `@electron/notarize@2.5.0`, requiring no new `devDependencies`). Verified the exact minimal Hardened Runtime entitlements, `electron-builder.yml` settings, `after-pack.js` conditional guard, DMG post-build notarization/stapling gap in `dmg-builder`, and secret contract (`CSC_LINK`, `CSC_KEY_PASSWORD`, `APPLE_API_KEY_BASE64` → `$RUNNER_TEMP/AuthKey.p8` as `APPLE_API_KEY`, `APPLE_API_KEY_ID`, `APPLE_API_ISSUER`, optional `APPLE_TEAM_ID`, with Apple ID fallback `APPLE_ID` + `APPLE_APP_SPECIFIC_PASSWORD` + `APPLE_TEAM_ID`).
- **SHL-117 (AS2 — gate, Done):** Outcome locked to **Direct Developer ID + Notarized DMG only** (no Mac App Store `mas` sandbox flavor in this change); secrets provisioned under the `sahilahuja@gmail.com` Apple Developer Program account.

## Why

HexoKit Desktop currently ships macOS DMGs with ad-hoc signatures only (`mac.identity: null` in `app/desktop/electron-builder.yml`, `CSC_IDENTITY_AUTO_DISCOVERY: "false"` in `.github/workflows/release.yml`, and `codesign --force --deep --sign -` in `app/desktop/after-pack.js`). This creates two recurring user-facing failures:

1. **TCC permission resets on every update:** Ad-hoc signatures bind macOS's Designated Requirement (`csreq` stored in `TCC.db`) to the build's **CDHash**, which changes whenever `app.asar` or `Info.plist` changes. Every desktop update therefore invalidates Accessibility and Screen Recording permissions, forcing users to re-grant them after each release.
2. **Gatekeeper warnings on quarantined downloads:** Manually downloaded DMGs carry `com.apple.quarantine` and fail Gatekeeper assessment ("Open Anyway" / Sequoia "app is damaged"), because they lack a Developer ID signature and an Apple notarization ticket.

Signing with a **Developer ID Application** certificate under macOS **Hardened Runtime** shifts the Designated Requirement to `identifier "ai.shll.run-kit"` + the Apple Developer ID certificate chain + `Team ID` (CDHash-independent), preserving TCC grants across updates, while notarizing and stapling both `.app` and `.dmg` eliminates Gatekeeper friction on all download channels (including offline mounts).

Making the pipeline **conditional on secrets** preserves zero-friction local builds (`just build-desktop mac`) and fork CI runs without Apple credentials by keeping clean ad-hoc signing as the automatic fallback.

## What Changes

### 1. Minimal Hardened Runtime Entitlements (`app/desktop/build/entitlements.mac.plist`)

Add `app/desktop/build/entitlements.mac.plist` with only the three entitlements required by Electron 45 (Chromium / V8) under Hardened Runtime (HexoKit Desktop uses `npmRebuild: false`, ships no native `.node` addons, and requests no camera/microphone/location entitlements):

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
  <dict>
    <key>com.apple.security.cs.allow-jit</key>
    <true/>
    <key>com.apple.security.cs.allow-unsigned-executable-memory</key>
    <true/>
    <key>com.apple.security.cs.disable-library-validation</key>
    <true/>
  </dict>
</plist>
```

Deliberately omitted: `com.apple.security.app-sandbox`, `com.apple.security.cs.allow-dyld-environment-variables`, `com.apple.security.cs.disable-executable-page-protection`, and `com.apple.security.device.*`.

### 2. Packaging Configuration (`app/desktop/electron-builder.yml`)

Update `app/desktop/electron-builder.yml` to enable Developer ID signing, Hardened Runtime, notarization, and DMG signing by default when signing credentials are present:

- Remove `mac.identity: null`.
- Add under `mac:`:
  ```yaml
  mac:
    category: public.app-category.developer-tools
    target:
      - target: dmg
        arch:
          - arm64
          - x64
    hardenedRuntime: true
    gatekeeperAssess: false
    entitlements: build/entitlements.mac.plist
    entitlementsInherit: build/entitlements.mac.plist
    notarize: true
  dmg:
    sign: true
  ```
- Keep `appId: ai.shll.run-kit` unchanged (critical so the Designated Requirement stays anchored on the existing OS bundle identity), `productName: HexoKit`, `afterPack: ./after-pack.js`, `artifactName`, `win`, `linux`, and `npmRebuild: false` intact.
- During apply, verify `app-builder-lib@26.18.0`'s exact handling of `mac.notarize: true` and `dmg.sign: true` when `CSC_IDENTITY_AUTO_DISCOVERY=false` and no Apple credentials are set — ensure unsigned/ad-hoc invocations pass `--config.mac.notarize=false` (and `--config.dmg.sign=false` if `dmg-builder` errors without a signing identity) so local and fork builds succeed cleanly.

### 3. Conditional Ad-Hoc Signing Hook (`app/desktop/after-pack.js`)

Update `app/desktop/after-pack.js` so it acts strictly as the **ad-hoc fallback** when Developer ID credentials are absent:

- Guard 1 (existing): return immediately if `context.electronPlatformName !== "darwin"`.
- Guard 2 (new): return immediately if `process.env.CSC_LINK` is non-empty (trimmed), because `electron-builder` will perform full Developer ID signing with Hardened Runtime + entitlements immediately after `afterPack`, followed by `@electron/notarize`.
- Otherwise (no `CSC_LINK` — local dev build or fork CI): run `codesign --force --deep --sign - <appPath>` as today so arm64 macOS can launch the ad-hoc-signed bundle and `codesign --verify --deep --strict` passes.
- Export pure decision/runner helpers (or accept an optional runner/env for testing while keeping `exports.default` as the `electron-builder` hook signature) so `node --test` can unit-test every branch on Linux without invoking `codesign`.

### 4. Local Build Script (`scripts/build-desktop.sh`)

Update `scripts/build-desktop.sh` so local macOS builds without `CSC_LINK` default to clean ad-hoc signing instead of auto-discovering whatever certificate happens to sit in the developer's login Keychain or attempting Apple notarization:

- When `TARGET=mac` and `${CSC_LINK:-}` is empty:
  - Default `CSC_IDENTITY_AUTO_DISCOVERY="${CSC_IDENTITY_AUTO_DISCOVERY:-false}"`.
  - Pass `--config.mac.notarize=false` (and `--config.dmg.sign=false` if needed by `dmg-builder@26.18.0`).
- When `CSC_LINK` is explicitly set in the caller's environment, let `electron-builder` run the full Developer ID signing + notarization flow unchanged.

### 5. Release Workflow (`desktop-macos` job in `.github/workflows/release.yml`)

Update the `desktop-macos` job in `.github/workflows/release.yml` to conditionally run full Developer ID signing, notarization, stapling, and strict verification when secrets are configured, and cleanly fall back to ad-hoc signing + `codesign --verify --deep --strict` when secrets are absent (e.g. forks):

1. **Detect signing credentials (`id: signing`)**:
   - Read secrets via step `env:`: `CSC_LINK`, `CSC_KEY_PASSWORD`, `APPLE_API_KEY_BASE64`, `APPLE_API_KEY_ID`, `APPLE_API_ISSUER`, `APPLE_TEAM_ID`, plus Apple ID fallback `APPLE_ID`, `APPLE_APP_SPECIFIC_PASSWORD`.
   - If `CSC_LINK` is empty: emit `signed=false` and `notarize_method=none` to `$GITHUB_OUTPUT` (log a clear notice that signing secrets are absent and the job is falling back to ad-hoc signing).
   - If `CSC_LINK` is non-empty:
     - Fail fast if `CSC_KEY_PASSWORD` is empty (`CSC_LINK is set without CSC_KEY_PASSWORD`).
     - Select notarization credentials:
       - Primary (App Store Connect API key): if `APPLE_API_KEY_BASE64`, `APPLE_API_KEY_ID`, and `APPLE_API_ISSUER` are all non-empty, decode `APPLE_API_KEY_BASE64` to `"$RUNNER_TEMP/AuthKey.p8"` (`chmod 600`), emit `notarize_method=api-key` and `api_key_path="$RUNNER_TEMP/AuthKey.p8"`.
       - Fallback (Apple ID + app-specific password): else if `APPLE_ID`, `APPLE_APP_SPECIFIC_PASSWORD`, and `APPLE_TEAM_ID` are all non-empty, emit `notarize_method=apple-id`.
       - Otherwise fail fast with an explicit error naming the missing notarization secrets — never silently ship a Developer-ID-signed but unnotarized DMG.
     - Emit `signed=true`.

2. **Build DMGs (Developer ID signed + notarized `.app`)** — `if: steps.signing.outputs.signed == 'true'`:
   - Pass `CSC_LINK`, `CSC_KEY_PASSWORD`, and the selected notarization env vars (`APPLE_API_KEY: ${{ steps.signing.outputs.api_key_path }}`, `APPLE_API_KEY_ID`, `APPLE_API_ISSUER`, or `APPLE_ID`, `APPLE_APP_SPECIFIC_PASSWORD`, `APPLE_TEAM_ID`). Note: `@electron/notarize@2.5.0` expects `APPLE_API_KEY` to be a **file path** to the `.p8` key, not raw PEM.
   - Run:
     ```bash
     cd app/desktop
     pnpm exec electron-builder --mac --publish never \
       --config.extraMetadata.version="${{ needs.prepare.outputs.version }}" \
       --config.forceCodeSigning=true
     ```
   - `electron-builder` signs each `.app` with Hardened Runtime + `entitlements.mac.plist`, notarizes and staples each `.app`, and signs each `.dmg`.

3. **Notarize and staple DMGs** — `if: steps.signing.outputs.signed == 'true'`:
   - Because `dmg-builder@26.18.0` does **not** notarize or staple the `.dmg` container itself, loop over `app/desktop/release/*.dmg` (guarding against unmatched globs via `shopt -s nullglob` and asserting at least one `.dmg` exists):
     - Submit via `xcrun notarytool submit "$dmg" ... --wait` using `--key "$APPLE_API_KEY" --key-id "$APPLE_API_KEY_ID" --issuer "$APPLE_API_ISSUER"` (when `notarize_method == 'api-key'`) or `--apple-id "$APPLE_ID" --password "$APPLE_APP_SPECIFIC_PASSWORD" --team-id "$APPLE_TEAM_ID"` (when `notarize_method == 'apple-id'`).
     - Staple via `xcrun stapler staple "$dmg"`.

4. **Build DMGs (ad-hoc signed fallback)** — `if: steps.signing.outputs.signed != 'true'`:
   - Set `CSC_IDENTITY_AUTO_DISCOVERY: "false"`.
   - Run `pnpm exec electron-builder --mac --publish never --config.extraMetadata.version="${{ needs.prepare.outputs.version }}" --config.mac.notarize=false` (plus `--config.dmg.sign=false` if required by `dmg-builder@26.18.0`), letting `after-pack.js` apply the ad-hoc signature.

5. **Verification gates**:
   - **Signed path (`if: steps.signing.outputs.signed == 'true'`)**:
     - Over every `app/desktop/release/mac*/*.app` (with `nullglob` + non-empty count check):
       - `codesign --verify --deep --strict --verbose=2 "$app"`
       - Inspect `codesign -dv --verbose=4 "$app" 2>&1`: assert `Authority=Developer ID Application`, assert Hardened Runtime flag (`runtime`), and when `APPLE_TEAM_ID` is set assert `TeamIdentifier=${APPLE_TEAM_ID}`.
       - `spctl --assess --type execute --verbose=4 "$app"`
       - `xcrun stapler validate "$app"`
     - Over every `app/desktop/release/*.dmg` (with `nullglob` + non-empty count check):
       - `codesign --verify --verbose=2 "$dmg"`
       - `xcrun stapler validate "$dmg"`
   - **Ad-hoc fallback path (`if: steps.signing.outputs.signed != 'true'`)**:
     - Over every `app/desktop/release/mac*/*.app` (with `nullglob` + non-empty count check):
       - `codesign --verify --deep --strict "$app"`
       - `codesign -dv "$app"`

6. **Clean up temporary API key** — `if: always() && steps.signing.outputs.api_key_path != ''`:
   - `rm -f "${{ steps.signing.outputs.api_key_path }}"`.

7. **Attach DMGs to release** (unchanged):
   - `gh release upload "${{ needs.prepare.outputs.tag }}" app/desktop/release/*.dmg --clobber`.

### 6. Unit Tests & Workflow Validation

- Add unit test coverage in `app/desktop/src/` (run by `just test-desktop-unit` / `node --test "dist/**/*.test.js"`):
  - Conditional signing decision & `after-pack.js` behavior: non-darwin no-op, darwin with `CSC_LINK` set skips `codesign`, darwin with `CSC_LINK` unset/empty/whitespace runs `codesign --force --deep --sign - <appPath>`.
  - Validate `app/desktop/build/entitlements.mac.plist` contains the exact three required Hardened Runtime entitlements and forbids `app-sandbox`, `allow-dyld-environment-variables`, `disable-executable-page-protection`, and `device.*`.
  - Validate `app/desktop/electron-builder.yml` declares `hardenedRuntime: true`, `gatekeeperAssess: false`, `entitlements` / `entitlementsInherit` pointing to `build/entitlements.mac.plist`, `notarize: true`, `dmg.sign: true`, and no `identity: null`.
- Validate `.github/workflows/release.yml` syntax and workflow lint checks (`actionlint` if installed, YAML parse, and shellcheck on script blocks where applicable).

### 7. Memory Documentation Updates

Update both memory files to reflect conditional Developer ID signing + notarization + stapling (and retain accurate documentation of the ad-hoc local/fork fallback):
- `docs/memory/hexokit/build-and-release.md`: update `desktop-macos` table row, per-job signing/notarization/stapling + verification gates prose, and local `scripts/build-desktop.sh` description.
- `docs/memory/hexokit/desktop-shell.md`: update `## Package Shape`, `## Packaging`, `## Release Packaging`, and `## Installation & Updates — xk desktop` (the "Notarization is deferred, not rejected" note is now superseded by conditional Developer ID signing + notarization).

## Affected Memory

- `hexokit/build-and-release`: (modify) Update `desktop-macos` CI job table, conditional Developer ID signing/notarization/stapling + verification gates (`codesign`, `spctl`, `stapler`), secret contract, and local `scripts/build-desktop.sh` ad-hoc default.
- `hexokit/desktop-shell`: (modify) Document `build/entitlements.mac.plist`, conditional Developer ID + Hardened Runtime + notarization packaging config, `after-pack.js` `CSC_LINK` guard, and update the notarization note in Packaging / Release Packaging / Installation & Updates.

## Impact

- **Packaging & build files:**
  - `app/desktop/build/entitlements.mac.plist` (new)
  - `app/desktop/electron-builder.yml` (modify)
  - `app/desktop/after-pack.js` (modify)
  - `scripts/build-desktop.sh` (modify)
- **CI / Release workflow:**
  - `.github/workflows/release.yml` (`desktop-macos` job only; `prepare`, `build-binary`, `publish`, `desktop-linux`, `desktop-windows` untouched)
- **Tests:**
  - New desktop unit test under `app/desktop/src/` covering `after-pack.js` conditional logic, `entitlements.mac.plist`, and `electron-builder.yml`
- **Dependencies:** None — `electron-builder@26.18.0` already bundles `@electron/osx-sign@1.3.3` and `@electron/notarize@2.5.0` in `app/desktop/pnpm-lock.yaml`.
- **Runtime / UI:** Zero changes to Electron main/preload/renderer code (`app/desktop/src/main.ts` etc.), Go backend, or frontend SPA. PR Evidence note per Constitution § PR Evidence: `No evidence: macOS-only build signing and release workflow change, no UI or CLI behavior change`.
- **Downstream handoff:** Unblocks `SHL-119` (`AS4 · Verify signed & notarized macOS upgrade preserves TCC permissions`) on real macOS hardware after the next release runs.

## Open Questions

None — `AS1` (`SHL-116`) audited the Electron 45 / `electron-builder` 26.18.0 recipe and `AS2` (`SHL-117`) locked the distribution scope to Direct Developer ID + Notarized DMG only. Two hardware-only runtime confirmations (`osascript` self-quit under Hardened Runtime and TCC persistence across signed updates) belong to downstream gate `SHL-119` (`AS4`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use the minimal 3-entitlement Hardened Runtime plist (`allow-jit`, `allow-unsigned-executable-memory`, `disable-library-validation`) for both `mac.entitlements` and `mac.entitlementsInherit`, omitting `app-sandbox` and device entitlements | Directly verified by upstream research `SHL-116` (`AS1`) for `electron@45.7.0` with `npmRebuild: false` and no native `.node` addons; `SHL-117` (`AS2`) locked outcome to Direct Developer ID + Notarized DMG only | S:95 R:90 A:95 D:95 |
| 2 | Certain | Use `electron-builder@26.18.0`'s bundled `@electron/osx-sign@1.3.3` and `@electron/notarize@2.5.0` with zero new `devDependencies`, plus a post-build `xcrun notarytool submit --wait` + `xcrun stapler staple` step for `.dmg` containers | Confirmed in `app/desktop/pnpm-lock.yaml` and `SHL-116`: `electron-builder` notarizes/staples `.app` before DMG assembly, while `dmg-builder` does not notarize/staple `.dmg` | S:95 R:90 A:95 D:95 |
| 3 | Confident | Support App Store Connect API key secrets (`APPLE_API_KEY_BASE64` decoded to `$RUNNER_TEMP/AuthKey.p8` as `APPLE_API_KEY`, `APPLE_API_KEY_ID`, `APPLE_API_ISSUER`) as primary notarization path, with Apple ID (`APPLE_ID`, `APPLE_APP_SPECIFIC_PASSWORD`, `APPLE_TEAM_ID`) as secondary fallback | `SHL-116` specified the API key checklist as primary and noted Apple ID + app-specific password as the fallback supported by `electron-builder@26.18.0`; supporting both in the credential-detection step costs ~10 lines and avoids blocking if `AS2` fell back to Apple ID | S:70 R:80 A:80 D:70 |
| 4 | Confident | Fail closed on partial signing secrets in `release.yml`: empty `CSC_LINK` falls back cleanly to ad-hoc signing, while non-empty `CSC_LINK` without `CSC_KEY_PASSWORD` or complete notarization credentials fails the job loudly | Prevents accidentally publishing a Developer-ID-signed but unnotarized DMG (which Gatekeeper still blocks) due to a typo or missing secret, while preserving fork/uncredentialed ad-hoc builds | S:65 R:80 A:80 D:75 |
| 5 | Confident | Default `CSC_IDENTITY_AUTO_DISCOVERY=false` and `--config.mac.notarize=false` in `scripts/build-desktop.sh` when `CSC_LINK` is unset on macOS | Matches `SHL-116`'s conditional fallback guidance so local `just build-desktop mac` runs stay deterministic and ad-hoc even on Macs with personal Keychain certs, while still allowing explicit `CSC_LINK` signed builds | S:75 R:85 A:80 D:75 |
| 6 | Certain | Validate `after-pack.js` conditional behavior, `entitlements.mac.plist`, `electron-builder.yml`, and `.github/workflows/release.yml` via Linux-runnable unit tests and workflow lint checks, deferring live `codesign`/`spctl`/`notarytool`/TCC runtime checks to macOS CI and downstream gate `SHL-119` (`AS4`) | PR CI and this workspace run on Linux (`ubuntu-24.04`) without Apple signing tools; `SHL-118` acceptance criteria explicitly target local/fork ad-hoc fallback, CI config validation, desktop tests, and workflow lint checks | S:90 R:90 A:95 D:90 |

6 assumptions (3 certain, 3 confident, 0 tentative, 0 unresolved).
