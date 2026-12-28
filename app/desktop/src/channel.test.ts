import assert from "node:assert/strict";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { channelProfile, parseDesktopChannel, readPackageChannel } from "./channel";

test("parseDesktopChannel accepts empty/stable/grid and rejects unknown values", () => {
  assert.equal(parseDesktopChannel(undefined), "stable");
  assert.equal(parseDesktopChannel(null), "stable");
  assert.equal(parseDesktopChannel(""), "stable");
  assert.equal(parseDesktopChannel("stable"), "stable");
  assert.equal(parseDesktopChannel("grid"), "grid");
  assert.throws(() => parseDesktopChannel("canary"), /Unknown hexokit desktop channel/);
});

test("channelProfile returns isolated stable and grid profiles", () => {
  const st = channelProfile("stable");
  assert.equal(st.productName, "HexoKit");
  assert.equal(st.configHomeName, "hexokit");
  assert.equal(st.useLegacyFallback, true);
  assert.deepEqual(st.cliBinaryCandidates, ["rk"]);
  assert.equal(st.cliFallbackBinary, "rk");
  assert.equal(st.linuxDesktopEntryName, "hexokit-desktop.desktop");
  assert.equal(st.skipLegacyUserDataMigration, false);

  const gr = channelProfile("grid");
  assert.equal(gr.productName, "HexoKit Grid");
  assert.equal(gr.configHomeName, "hexokit-grid");
  assert.equal(gr.useLegacyFallback, false);
  assert.deepEqual(gr.cliBinaryCandidates, ["xk-grid", "hexokit-grid"]);
  assert.equal(gr.cliFallbackBinary, "xk-grid");
  assert.equal(gr.linuxDesktopEntryName, "hexokit-grid-desktop.desktop");
  assert.equal(gr.skipLegacyUserDataMigration, true);

  gr.cliBinaryCandidates[0] = "mutated";
  assert.deepEqual(channelProfile("grid").cliBinaryCandidates, ["xk-grid", "hexokit-grid"]);
});

test("readPackageChannel reads hexokitChannel metadata and defaults to stable", () => {
  const dir = mkdtempSync(join(tmpdir(), "rk-desktop-channel-"));
  const stablePkg = join(dir, "stable.json");
  writeFileSync(stablePkg, JSON.stringify({ name: "hexokit-desktop", version: "4.0.0" }));
  assert.equal(readPackageChannel(stablePkg), "stable");

  const gridPkg = join(dir, "grid.json");
  writeFileSync(
    gridPkg,
    JSON.stringify({ name: "hexokit-desktop", version: "4.1.0-grid.1", hexokitChannel: "grid" }),
  );
  assert.equal(readPackageChannel(gridPkg), "grid");

  const invalidPkg = join(dir, "invalid.json");
  writeFileSync(invalidPkg, JSON.stringify({ name: "hexokit-desktop", hexokitChannel: "bogus" }));
  assert.throws(() => readPackageChannel(invalidPkg), /Unknown hexokit desktop channel/);

  assert.equal(readPackageChannel(join(dir, "missing.json")), "stable");
});
