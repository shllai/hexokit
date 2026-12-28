/**
 * node:test suite covering macOS conditional signing & notarization config:
 * `after-pack.js` fallback logic, `build/entitlements.mac.plist`,
 * `electron-builder.yml`, and `scripts/build-desktop.sh`.
 *
 * Compiled output is excluded from packaging via the electron-builder `files`
 * pattern.
 */
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";

const DESKTOP_ROOT = path.resolve(__dirname, "..");
const REPO_ROOT = path.resolve(DESKTOP_ROOT, "..", "..");

interface AfterPackContext {
  electronPlatformName: string;
  appOutDir: string;
  packager: { appInfo: { productFilename: string } };
}

interface ExecCall {
  cmd: string;
  args: string[];
  opts: { stdio: string };
}

interface AfterPackModule {
  default: (
    context: AfterPackContext,
    options?: {
      env?: NodeJS.ProcessEnv;
      execFileSync?: (cmd: string, args: string[], opts: { stdio: string }) => void;
    },
  ) => void;
  shouldAdHocSign: (electronPlatformName: string, env?: NodeJS.ProcessEnv) => boolean;
}

function loadAfterPack(): AfterPackModule {
  // Loaded dynamically so tsconfig's rootDir ("src") does not absorb the
  // build-time root hook file.
  const mod: unknown = require(path.join(DESKTOP_ROOT, "after-pack.js"));
  if (
    typeof mod !== "object" ||
    mod === null ||
    typeof (mod as Record<string, unknown>).default !== "function" ||
    typeof (mod as Record<string, unknown>).shouldAdHocSign !== "function"
  ) {
    throw new Error("after-pack.js did not export default and shouldAdHocSign functions");
  }
  return mod as AfterPackModule;
}

const DARWIN_CONTEXT: AfterPackContext = {
  electronPlatformName: "darwin",
  appOutDir: "/tmp/release/mac-arm64",
  packager: { appInfo: { productFilename: "HexoKit" } },
};

test("shouldAdHocSign is true only on darwin when CSC_LINK is unset, empty, or whitespace", () => {
  const { shouldAdHocSign } = loadAfterPack();
  assert.equal(shouldAdHocSign("darwin", {}), true);
  assert.equal(shouldAdHocSign("darwin", { CSC_LINK: "" }), true);
  assert.equal(shouldAdHocSign("darwin", { CSC_LINK: "   \t\n" }), true);
  assert.equal(shouldAdHocSign("darwin", { CSC_LINK: "MIIK..." }), false);
  assert.equal(shouldAdHocSign("linux", {}), false);
  assert.equal(shouldAdHocSign("win32", {}), false);
});

test("afterPack runs deep ad-hoc codesign on darwin without CSC_LINK", () => {
  const { default: afterPack } = loadAfterPack();
  const calls: ExecCall[] = [];
  afterPack(DARWIN_CONTEXT, {
    env: {},
    execFileSync(cmd, args, opts) {
      calls.push({ cmd, args, opts });
    },
  });
  assert.deepEqual(calls, [
    {
      cmd: "codesign",
      args: ["--force", "--deep", "--sign", "-", "/tmp/release/mac-arm64/HexoKit.app"],
      opts: { stdio: "inherit" },
    },
  ]);
});

test("afterPack skips codesign on darwin when CSC_LINK is set", () => {
  const { default: afterPack } = loadAfterPack();
  const calls: ExecCall[] = [];
  afterPack(DARWIN_CONTEXT, {
    env: { CSC_LINK: "base64-p12-cert" },
    execFileSync(cmd, args, opts) {
      calls.push({ cmd, args, opts });
    },
  });
  assert.equal(calls.length, 0);
});

test("afterPack skips codesign on non-darwin platforms", () => {
  const { default: afterPack } = loadAfterPack();
  const calls: ExecCall[] = [];
  for (const electronPlatformName of ["linux", "win32"]) {
    afterPack(
      { ...DARWIN_CONTEXT, electronPlatformName },
      {
        env: {},
        execFileSync(cmd, args, opts) {
          calls.push({ cmd, args, opts });
        },
      },
    );
  }
  assert.equal(calls.length, 0);
});

test("entitlements.mac.plist declares exactly the three minimal Electron 45 Hardened Runtime keys", () => {
  const plistPath = path.join(DESKTOP_ROOT, "build", "entitlements.mac.plist");
  const xml = fs.readFileSync(plistPath, "utf8");

  assert.match(xml, /^<\?xml version="1\.0" encoding="UTF-8"\?>/);
  assert.match(xml, /<plist version="1\.0">/);
  assert.match(xml, /<\/plist>\s*$/);

  const entries = [...xml.matchAll(/<key>([^<]+)<\/key>\s*<(true|false)\/>/g)].map((m) => [
    m[1],
    m[2],
  ]);
  assert.deepEqual(entries, [
    ["com.apple.security.cs.allow-jit", "true"],
    ["com.apple.security.cs.allow-unsigned-executable-memory", "true"],
    ["com.apple.security.cs.disable-library-validation", "true"],
  ]);

  // Every <key> element must be accounted for above — no hidden or forbidden keys.
  const allKeys = [...xml.matchAll(/<key>([^<]+)<\/key>/g)].map((m) => m[1]);
  assert.equal(allKeys.length, 3);
  for (const forbidden of [
    "com.apple.security.app-sandbox",
    "com.apple.security.cs.allow-dyld-environment-variables",
    "com.apple.security.cs.disable-executable-page-protection",
    "com.apple.security.device.",
  ]) {
    assert.equal(xml.includes(forbidden), false, `entitlements must omit ${forbidden}`);
  }
});

test("electron-builder.yml configures Hardened Runtime, entitlements, notarization, and dmg signing", () => {
  const yml = fs.readFileSync(path.join(DESKTOP_ROOT, "electron-builder.yml"), "utf8");
  const uncommented = yml
    .split("\n")
    .filter((line) => !line.trimStart().startsWith("#"))
    .join("\n");

  assert.match(uncommented, /^appId:\s*ai\.shll\.run-kit$/m);
  assert.match(uncommented, /^productName:\s*HexoKit$/m);
  assert.doesNotMatch(uncommented, /^\s*identity:\s*null\b/m);
  assert.match(uncommented, /^\s+hardenedRuntime:\s*true$/m);
  assert.match(uncommented, /^\s+gatekeeperAssess:\s*false$/m);
  assert.match(uncommented, /^\s+entitlements:\s*build\/entitlements\.mac\.plist$/m);
  assert.match(uncommented, /^\s+entitlementsInherit:\s*build\/entitlements\.mac\.plist$/m);
  assert.match(uncommented, /^\s+notarize:\s*true$/m);
  assert.match(uncommented, /^dmg:\n\s+sign:\s*true$/m);
  assert.match(uncommented, /^afterPack:\s*\.\/after-pack\.js$/m);
});

test("build-desktop.sh defaults macOS local builds without CSC_LINK to ad-hoc signing", () => {
  const script = fs.readFileSync(path.join(REPO_ROOT, "scripts", "build-desktop.sh"), "utf8");
  assert.match(script, /CSC_IDENTITY_AUTO_DISCOVERY="\$\{CSC_IDENTITY_AUTO_DISCOVERY:-false\}"/);
  assert.match(script, /--config\.mac\.notarize=false/);
});
