/**
 * Release channel identity for the Electron desktop shell.
 *
 * Deliberately electron-free with zero runtime dependencies so unit tests run
 * under plain `node --test`. Packaged builds stamp `hexokitChannel: "grid"`
 * into package.json via `--config.extraMetadata.hexokitChannel=grid`;
 * unpackaged dev runs and stable builds default to `"stable"`.
 */
import { readFileSync } from "node:fs";
import { join } from "node:path";

export type DesktopChannel = "stable" | "grid";

export interface ChannelProfile {
  channel: DesktopChannel;
  productName: string;
  userDataDirName: string;
  configHomeName: string;
  useLegacyFallback: boolean;
  cliBinaryCandidates: string[];
  cliFallbackBinary: string;
  cliDisplayName: string;
  defaultPort: number;
  linuxDesktopEntryName: string;
  skipLegacyUserDataMigration: boolean;
}

export type UserDataIsolationPlan =
  | { isolate: false }
  | { isolate: true; appName: string; userDataPath: string };

const STABLE_PROFILE: ChannelProfile = {
  channel: "stable",
  productName: "HexoKit",
  userDataDirName: "hexokit-desktop",
  configHomeName: "hexokit",
  useLegacyFallback: true,
  cliBinaryCandidates: ["rk"],
  cliFallbackBinary: "rk",
  cliDisplayName: "xk",
  defaultPort: 6123,
  linuxDesktopEntryName: "hexokit-desktop.desktop",
  skipLegacyUserDataMigration: false,
};

const GRID_PROFILE: ChannelProfile = {
  channel: "grid",
  productName: "HexoKit Grid",
  userDataDirName: "hexokit-grid-desktop",
  configHomeName: "hexokit-grid",
  useLegacyFallback: false,
  cliBinaryCandidates: ["xk-grid", "hexokit-grid"],
  cliFallbackBinary: "xk-grid",
  cliDisplayName: "xk-grid",
  defaultPort: 6133,
  linuxDesktopEntryName: "hexokit-grid-desktop.desktop",
  skipLegacyUserDataMigration: true,
};

export function parseDesktopChannel(raw: unknown): DesktopChannel {
  if (raw === undefined || raw === null || raw === "" || raw === "stable") {
    return "stable";
  }
  if (raw === "grid") {
    return "grid";
  }
  throw new Error(`Unknown hexokit desktop channel: ${String(raw)}`);
}

export function channelProfile(channel: DesktopChannel): ChannelProfile {
  const base = channel === "grid" ? GRID_PROFILE : STABLE_PROFILE;
  return {
    ...base,
    cliBinaryCandidates: [...base.cliBinaryCandidates],
  };
}

export function readPackageChannel(pkgPath: string = join(__dirname, "..", "package.json")): DesktopChannel {
  try {
    const raw = readFileSync(pkgPath, "utf8");
    const parsed: unknown = JSON.parse(raw);
    if (typeof parsed === "object" && parsed !== null && "hexokitChannel" in parsed) {
      return parseDesktopChannel((parsed as { hexokitChannel?: unknown }).hexokitChannel);
    }
    return "stable";
  } catch (err) {
    if (err instanceof Error && err.message.startsWith("Unknown hexokit desktop channel")) {
      throw err;
    }
    return "stable";
  }
}

/**
 * True when the caller explicitly pinned a userData directory via Electron's
 * `--user-data-dir` flag (e.g. Playwright e2e / shell demo launchers) or
 * `RK_DESKTOP_USER_DATA`. Stops scanning argv at the `--` option terminator.
 */
export function hasExplicitUserDataOverride(
  argv: readonly string[],
  env: NodeJS.ProcessEnv = process.env,
): boolean {
  if (env.RK_DESKTOP_USER_DATA?.trim()) return true;
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === "--") break;
    if (arg === "--user-data-dir" || arg.startsWith("--user-data-dir=")) return true;
  }
  return false;
}

/**
 * Decide whether main.ts should isolate `app.setName` and `app.setPath("userData")`
 * BEFORE `app.requestSingleInstanceLock()`. Stable builds never redirect
 * `userData` (zero change for existing installs); non-stable channels isolate
 * to `<appDataDir>/<profile.userDataDirName>` unless an explicit override is
 * already active.
 */
export function resolveUserDataIsolation(
  profile: ChannelProfile,
  appDataDir: string,
  argv: readonly string[],
  env: NodeJS.ProcessEnv = process.env,
  hasCliSwitch: boolean = false,
): UserDataIsolationPlan {
  if (profile.channel === "stable") return { isolate: false };
  if (hasCliSwitch || hasExplicitUserDataOverride(argv, env)) return { isolate: false };
  return {
    isolate: true,
    appName: profile.productName,
    userDataPath: join(appDataDir, profile.userDataDirName),
  };
}
