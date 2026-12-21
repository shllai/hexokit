import { strict as assert } from "node:assert";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { budget, runUnit, units } from "./run-check.mjs";

test("the maximum includes cleanup and a caller can only shorten it", () => {
  assert.equal(budget(), 360_000);
  assert.equal(budget("60"), 60_000);
  for (const invalid of ["0", "-1", "361", "", "1m", "NaN"]) {
    assert.throws(() => budget(invalid), /RK_CHECK_SECONDS/);
  }
});

test("default shards cover the entire range and explicit filters run once", () => {
  const command = ["--shards=2", "pnpm", "test", "--"];
  assert.deepEqual(units(command), [
    ["pnpm", "test", "--shard=1/2"],
    ["pnpm", "test", "--shard=2/2"],
  ]);
  for (const filter of [["--shard=4/8"], ["-g", "two words"]]) {
    assert.deepEqual(units([...command, ...filter]), [["pnpm", "test", ...filter]]);
  }
  assert.deepEqual(units(["bench", "--only", "echo"]), [["bench", "--only", "echo"]]);
});

test("preserve success, failures and missing executables", async () => {
  assert.equal(await runUnit(["true"], 2000), 0);
  assert.equal(await runUnit(["sh", "-c", "exit 17"], 2000), 17);
  assert.equal(await runUnit(["./no-such-executable"], 2000), 127);
});

test("a timeout signals the group, allows cleanup and still fails", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "check-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const marker = join(dir, "cleanup");
  const script = 'trap \'echo done > "$1"; exit 0\' TERM; sleep 8';
  assert.equal(await runUnit(["bash", "-c", script, "test", marker], 1000), 124);
  assert.equal(readFileSync(marker, "utf8"), "done\n");
});

test("a check ignoring TERM is killed at the hard deadline", async () => {
  const start = performance.now();
  assert.equal(await runUnit(["sh", "-c", "trap '' TERM; exec sleep 8"], 1000), 124);
  assert.ok(performance.now() - start < 4000);
});
