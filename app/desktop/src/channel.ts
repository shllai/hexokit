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
  configHomeName: string;
  useLegacyFallback: boolean;
  cliBinaryCandidates: string[];
  cliFallbackBinary: string;
  linuxDesktopEntryName: string;
  skipLegacyUserDataMigration: boolean;
}

const STABLE_PROFILE: ChannelProfile = {
  channel: "stable",
  productName: "HexoKit",
  configHomeName: "hexokit",
  useLegacyFallback: true,
  cliBinaryCandidates: ["rk"],
  cliFallbackBinary: "rk",
  linuxDesktopEntryName: "hexokit-desktop.desktop",
  skipLegacyUserDataMigration: false,
};

const GRID_PROFILE: ChannelProfile = {
  channel: "grid",
  productName: "HexoKit Grid",
  configHomeName: "hexokit-grid",
  useLegacyFallback: false,
  cliBinaryCandidates: ["xk-grid", "hexokit-grid"],
  cliFallbackBinary: "xk-grid",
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
