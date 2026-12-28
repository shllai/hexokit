/**
 * electron-builder afterPack hook: conditional ad-hoc signing fallback for macOS.
 *
 * When CSC_LINK is set (official Developer ID release builds), this hook is a
 * no-op so electron-builder performs full Developer ID signing with Hardened
 * Runtime + entitlements followed by Apple notarization.
 *
 * When CSC_LINK is absent (local `just build-desktop` runs and uncredentialed
 * fork CI builds with CSC_IDENTITY_AUTO_DISCOVERY=false), electron-builder
 * skips macOS signing entirely — leaving arm64 binaries unlaunchable and
 * failing `codesign --verify --deep --strict`. Force a fresh deep ad-hoc
 * signature over the packed `.app` before DMG assembly.
 *
 * Build-time only — not part of the packaged app (`files` ships `dist/**`).
 */
const { execFileSync } = require("node:child_process");
const path = require("node:path");

function shouldAdHocSign(electronPlatformName, env = process.env) {
  // Mac-only: Windows ships unsigned and Linux needs no signing.
  if (electronPlatformName !== "darwin") return false;
  return !(env.CSC_LINK && env.CSC_LINK.trim().length > 0);
}

function afterPack(context, options = {}) {
  const env = options.env ?? process.env;
  const run = options.execFileSync ?? execFileSync;
  if (!shouldAdHocSign(context.electronPlatformName, env)) return;
  const appPath = path.join(
    context.appOutDir,
    `${context.packager.appInfo.productFilename}.app`,
  );
  run("codesign", ["--force", "--deep", "--sign", "-", appPath], {
    stdio: "inherit",
  });
}

exports.default = afterPack;
exports.shouldAdHocSign = shouldAdHocSign;
