// One isolated process group per check. Leave time inside the deadline for
// the rig's EXIT traps (including WAN shaping and private server cleanup).
import { spawn } from "node:child_process";
import { constants } from "node:os";
import { pathToFileURL } from "node:url";

export function budget(value = "360") {
  if (!/^\d+$/.test(value) || Number(value) < 1 || Number(value) > 360) {
    throw new Error("RK_CHECK_SECONDS must be an integer from 1 to 360");
  }
  return Number(value) * 1000;
}

// Playwright and Vitest both accept --shard=i/n. Explicit selectors and
// CI's own shard assignments must pass through exactly once.
export function units(argv) {
  if (!argv[0]?.startsWith("--shards=")) return [argv];
  const count = Number(argv[0].slice("--shards=".length));
  const split = argv.indexOf("--");
  if (!Number.isInteger(count) || count < 1 || split < 2) throw new Error("invalid shard command");
  const command = argv.slice(1, split);
  const selectors = argv.slice(split + 1);
  if (selectors.length) return [[...command, ...selectors]];
  return Array.from({ length: count }, (_, index) => [...command, `--shard=${index + 1}/${count}`]);
}

export function runUnit([command, ...args], limit) {
  const start = performance.now();
  const label = [command, ...args].join(" ");
  console.error(`[check] ${label} (limit ${limit / 1000}s)`);
  return new Promise((resolve) => {
    const child = spawn(command, args, { stdio: "inherit", detached: true });
    let stopped;
    let killTimer;
    const grace = Math.min(15_000, limit / 10);
    const deadline = setTimeout(() => {
      console.error(`[check] timeout, cleaning up ${label}. Diagnose before retrying.`);
      stop(124);
    }, limit - grace);

    function signalGroup(signal) {
      if (!child.pid) return false;
      try {
        return process.kill(-child.pid, signal);
      } catch (err) {
        if (err.code !== "ESRCH") throw err;
        return false;
      }
    }
    function stop(code) {
      if (stopped) return;
      stopped = code;
      clearTimeout(deadline);
      signalGroup("SIGTERM");
      killTimer = setTimeout(() => signalGroup("SIGKILL"), grace);
    }
    const handlers = ["SIGINT", "SIGTERM", "SIGHUP"].map((sig) => {
      const handler = () => stop(128 + constants.signals[sig]);
      process.on(sig, handler);
      return [sig, handler];
    });
    child.once("error", (err) => console.error(`[check] ${err.message}`));
    child.once("close", (code, signal) => {
      clearTimeout(deadline);
      // A wrapper can finish before a nested rig's EXIT trap has removed
      // shaping and sockets. Keep the cleanup window for that group.
      if (!stopped || !signalGroup(0)) clearTimeout(killTimer);
      for (const [sig, handler] of handlers) process.off(sig, handler);
      const result = stopped ?? (signal ? 128 + constants.signals[signal] : code < 0 ? 127 : code);
      const seconds = ((performance.now() - start) / 1000).toFixed(1);
      console.error(`[check] ${label} · ${seconds}s · exit ${result}`);
      resolve(result);
    });
  });
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const limit = budget(process.env.RK_CHECK_SECONDS);
  for (const command of units(process.argv.slice(2))) {
    process.exitCode = await runUnit(command, limit);
    if (process.exitCode) break;
  }
}
