/**
 * Unified terminal-stack benchmark suite (`just bench-terminal`).
 *
 * Excluded from `just test-e2e` and CI (`playwright.bench.config.ts` targets
 * `./tests/bench`). Measures four browser workload groups gated by
 * `BENCH_ONLY`: `switch`, `echo`, and `flood`. Writes raw metrics JSON
 * to `BENCH_BROWSER_OUT_JSON`.
 *
 * All subprocess calls use `execFileSync` with argument arrays and explicit
 * timeouts — never shell strings. Never touches live `xk serve` or user tmux
 * servers.
 */
import { test, expect, type Browser, type CDPSession, type Page } from "@playwright/test";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import { harnessOrigin, harnessPort } from "../e2e/_harness";
import {
  INSTALL_RECV_STAMP,
  INSTALL_SEND_STAMP,
  measureEcho,
  percentile,
  percentiles,
  terminalBufferContains,
  waitForMarkerInTerminal,
  type Percentiles,
} from "../e2e/_perf";
import { READY_TIMEOUT, gotoServerReady, gotoWindow, resolveWindow, seedComposeStrip } from "../e2e/_ready";
import {
  TMUX_SERVER,
  capturePane,
  createSession,
  killSession,
  paneIdForWindow,
  sendKeysToPane,
  setWindowOption,
} from "../e2e/_tmux";

const EXEC_TIMEOUT_MS = 10_000;
const SWITCH_TRIALS = 20;
const ECHO_IDLE_TRIALS = 30;
const ECHO_FLOOD_TRIALS = 25;
const ECHO_DEADLINE_MS = 5_000;
const CAT_20MB_LINE_COUNT = 283_400; // ~20.97 MB of ANSI-styled 74B lines
const TUI_FRAME_COUNT = 300; // 5s at 60 Hz

const ONLY_SET = new Set(
  (process.env.BENCH_ONLY ?? "switch,echo,flood")
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean),
);

const BASE = harnessOrigin();

interface SwitchMetrics extends Percentiles {
  mask_rate: number;
}

interface BrowserMetrics {
  switch_same_session_ms?: SwitchMetrics;
  switch_cross_session_ms?: SwitchMetrics;
  switch_isolated_ms?: Percentiles;
  echo_idle_ms?: Percentiles;
  echo_baseline_ms?: number;
  echo_tax_ms?: number;
  echo_under_flood_ms?: Percentiles;
  flood_cat_20mb?: {
    wall_ms: number;
    ws_kb: number;
    long_tasks: number;
    raf_p99_ms: number;
    daemon_cpu_pct: number;
    tmux_cpu_pct: number;
  };
  flood_tui_5s?: {
    ws_kb: number;
    ws_msg_per_sec: number;
    renderer_cpu_pct: number;
    main_thread_pct: number;
    long_tasks: number;
    raf_p99_ms: number;
  };
}

const collectedMetrics: BrowserMetrics = {};
const activeSessions = new Set<string>();
let benchTmpDir = "";

function roundTo(val: number, decimals = 2): number {
  if (!Number.isFinite(val)) return 0;
  const f = 10 ** decimals;
  return Math.round(val * f) / f;
}

function trackSession(name: string): void {
  activeSessions.add(name);
}

function getClkTck(): number {
  try {
    const out = execFileSync("getconf", ["CLK_TCK"], {
      encoding: "utf8",
      timeout: EXEC_TIMEOUT_MS,
    }).trim();
    const n = Number(out);
    return Number.isFinite(n) && n > 0 ? n : 100;
  } catch {
    return 100;
  }
}

const CLK_TCK = getClkTck();

function resolveBackendPid(): number | null {
  const pidFile = process.env.BENCH_BACKEND_PID_FILE;
  if (pidFile) {
    try {
      const raw = fs.readFileSync(pidFile, "utf8").trim();
      const pid = Number(raw);
      if (Number.isInteger(pid) && pid > 0) return pid;
    } catch {
      // fall through to listener lookup
    }
  }
  const port = process.env.BENCH_BACKEND_PORT ?? String(harnessPort() + 1);
  try {
    const out = execFileSync("lsof", [`-iTCP:${port}`, "-sTCP:LISTEN", "-t"], {
      encoding: "utf8",
      timeout: EXEC_TIMEOUT_MS,
    }).trim();
    const first = Number(out.split(/\s+/)[0]);
    return Number.isInteger(first) && first > 0 ? first : null;
  } catch {
    return null;
  }
}

function resolveTmuxServerPid(): number | null {
  try {
    const out = execFileSync(
      "tmux",
      ["-L", TMUX_SERVER, "display-message", "-p", "#{pid}"],
      { encoding: "utf8", timeout: EXEC_TIMEOUT_MS },
    ).trim();
    const pid = Number(out);
    return Number.isInteger(pid) && pid > 0 ? pid : null;
  } catch {
    return null;
  }
}

function parsePsCpuSeconds(raw: string): number {
  const s = raw.trim();
  if (!s) return 0;
  // Format: [[DD-]HH:]MM:SS[.cs]
  const dayParts = s.split("-");
  let days = 0;
  let timePart = s;
  if (dayParts.length === 2) {
    days = Number(dayParts[0]) || 0;
    timePart = dayParts[1];
  }
  const parts = timePart.split(":").map(Number);
  if (parts.some((p) => !Number.isFinite(p))) return 0;
  let sec = 0;
  if (parts.length === 3) sec = parts[0] * 3600 + parts[1] * 60 + parts[2];
  else if (parts.length === 2) sec = parts[0] * 60 + parts[1];
  else if (parts.length === 1) sec = parts[0];
  return days * 86400 + sec;
}

function readProcCpuSeconds(pid: number | null): number {
  if (!pid) return 0;
  if (process.platform === "linux") {
    try {
      const stat = fs.readFileSync(`/proc/${pid}/stat`, "utf8");
      const rparen = stat.lastIndexOf(")");
      if (rparen === -1) return 0;
      const fields = stat.slice(rparen + 2).trim().split(/\s+/);
      const utime = Number(fields[11] ?? 0);
      const stime = Number(fields[12] ?? 0);
      return (utime + stime) / CLK_TCK;
    } catch {
      return 0;
    }
  }
  try {
    const out = execFileSync("ps", ["-o", "cputime=", "-p", String(pid)], {
      encoding: "utf8",
      timeout: EXEC_TIMEOUT_MS,
    });
    return parsePsCpuSeconds(out);
  } catch {
    return 0;
  }
}

const INSTALL_BENCH_PAGE_OBSERVERS = () => {
  const w = window as unknown as {
    __rkBenchLongTasks?: number;
    __rkBenchRafDeltas?: number[];
    __rkBenchSampling?: boolean;
    __rkBenchReset?: () => void;
    __rkBenchRead?: () => { longTasks: number; rafDeltas: number[] };
  };
  w.__rkBenchLongTasks = 0;
  w.__rkBenchRafDeltas = [];
  w.__rkBenchSampling = false;

  if (typeof PerformanceObserver === "function") {
    try {
      const obs = new PerformanceObserver((list) => {
        if (!w.__rkBenchSampling) return;
        w.__rkBenchLongTasks = (w.__rkBenchLongTasks ?? 0) + list.getEntries().length;
      });
      obs.observe({ type: "longtask", buffered: false });
    } catch {
      // longtask unsupported
    }
  }

  let lastTs = 0;
  const onFrame = (ts: number) => {
    if (w.__rkBenchSampling && lastTs > 0) {
      const deltas = (w.__rkBenchRafDeltas ??= []);
      if (deltas.length < 5_000) deltas.push(ts - lastTs);
    }
    lastTs = ts;
    requestAnimationFrame(onFrame);
  };
  requestAnimationFrame(onFrame);

  w.__rkBenchReset = () => {
    w.__rkBenchLongTasks = 0;
    w.__rkBenchRafDeltas = [];
    w.__rkBenchSampling = true;
  };
  w.__rkBenchRead = () => {
    w.__rkBenchSampling = false;
    return {
      longTasks: w.__rkBenchLongTasks ?? 0,
      rafDeltas: [...(w.__rkBenchRafDeltas ?? [])],
    };
  };
};

interface CdpSample {
  wallMs: number;
  rendererCpuSec: number;
  taskDurationSec: number;
  wsFrames: number;
  wsBytes: number;
}

async function attachBenchCdp(browser: Browser, page: Page) {
  const browserCdp: CDPSession = await browser.newBrowserCDPSession();
  const cdp: CDPSession = await page.context().newCDPSession(page);
  await cdp.send("Performance.enable");
  await cdp.send("Network.enable");

  const reqUrls = new Map<string, string>();
  let wsFrames = 0;
  let wsBytes = 0;

  cdp.on("Network.webSocketCreated", (e) => {
    reqUrls.set(e.requestId, e.url);
  });
  cdp.on("Network.webSocketFrameReceived", (e) => {
    const url = reqUrls.get(e.requestId) ?? "";
    if (!/\/ws\/terminals(\?|$)/.test(url)) return;
    wsFrames += 1;
    const frame = e.response;
    wsBytes +=
      frame.opcode === 1
        ? Buffer.byteLength(frame.payloadData, "utf8")
        : Buffer.from(frame.payloadData, "base64").length;
  });

  async function snapshot(): Promise<CdpSample> {
    const [procRes, perfRes] = await Promise.all([
      browserCdp.send("SystemInfo.getProcessInfo"),
      cdp.send("Performance.getMetrics"),
    ]);
    const rendererCpuSec = procRes.processInfo
      .filter((p) => p.type === "renderer")
      .reduce((acc, p) => acc + p.cpuTime, 0);
    const taskMetric = perfRes.metrics.find((m) => m.name === "TaskDuration");
    return {
      wallMs: performance.now(),
      rendererCpuSec,
      taskDurationSec: taskMetric?.value ?? 0,
      wsFrames,
      wsBytes,
    };
  }

  return { snapshot };
}

async function runSidebarSwitchTrial(
  page: Page,
  targetRowWindowId: string,
  targetTermWindowId: string,
  targetMarker: string,
): Promise<{ ms: number; masked: boolean }> {
  const row = page
    .locator("nav[aria-label='Groups']")
    .locator(`[data-window-id="${targetRowWindowId}"]`)
    .getByRole("button")
    .first();
  await expect(row).toBeVisible({ timeout: READY_TIMEOUT });

  // Track any appearance of `.rk-window-switch-mask` during the switch.
  await page.evaluate(() => {
    const w = window as unknown as {
      __rkMaskSeen?: boolean;
      __rkMaskObs?: MutationObserver;
    };
    w.__rkMaskSeen = document.querySelector(".rk-window-switch-mask") !== null;
    w.__rkMaskObs?.disconnect();
    const obs = new MutationObserver(() => {
      if (document.querySelector(".rk-window-switch-mask") !== null) {
        w.__rkMaskSeen = true;
      }
    });
    obs.observe(document.body, { childList: true, subtree: true, attributes: true });
    w.__rkMaskObs = obs;
  });

  const t0 = performance.now();
  await row.click();
  await waitForMarkerInTerminal(page, targetTermWindowId, targetMarker, READY_TIMEOUT);
  const ms = performance.now() - t0;

  const masked = await page.evaluate(() => {
    const w = window as unknown as {
      __rkMaskSeen?: boolean;
      __rkMaskObs?: MutationObserver;
    };
    w.__rkMaskObs?.disconnect();
    return Boolean(w.__rkMaskSeen);
  });

  // Ensure any switch mask has settled before the next trial.
  await expect(page.locator(".rk-window-switch-mask")).toHaveCount(0, {
    timeout: READY_TIMEOUT,
  });

  return { ms, masked };
}

test.describe("Terminal Benchmark Suite", () => {
  test.beforeAll(() => {
    benchTmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "rk-bench-scripts-"));
  });

  test.afterAll(() => {
    for (const s of activeSessions) {
      killSession(s);
    }
    if (benchTmpDir) {
      fs.rmSync(benchTmpDir, { recursive: true, force: true });
    }
    const outPath = process.env.BENCH_BROWSER_OUT_JSON;
    if (outPath) {
      fs.mkdirSync(path.dirname(path.resolve(outPath)), { recursive: true });
      fs.writeFileSync(outPath, `${JSON.stringify(collectedMetrics, null, 2)}\n`);
    }
  });

  if (ONLY_SET.has("switch")) {
    test("workload: switch (same-session, cross-session, isolated)", async ({ page }) => {
      const ts = Date.now();
      const sameSess = `bench-sw-same-${ts}`;
      const cs1Sess = `bench-sw-cs1-${ts}`;
      const cs2Sess = `bench-sw-cs2-${ts}`;
      const isoHostSess = `bench-iso-host-${ts}`;
      const isoForSess = `bench-iso-for-${ts}`;
      for (const s of [sameSess, cs1Sess, cs2Sess, isoHostSess, isoForSess]) {
        trackSession(s);
      }

      createSession(sameSess, {
        windows: [
          { name: "sw-a", command: "sh -c 'printf \"\\nBENCH_SW_A\\n\"; sleep 600'" },
          { name: "sw-b", command: "sh -c 'printf \"\\nBENCH_SW_B\\n\"; sleep 600'" },
        ],
      });
      createSession(cs1Sess, {
        windows: [{ name: "cs-1", command: "sh -c 'printf \"\\nBENCH_CS_1\\n\"; sleep 600'" }],
      });
      createSession(cs2Sess, {
        windows: [{ name: "cs-2", command: "sh -c 'printf \"\\nBENCH_CS_2\\n\"; sleep 600'" }],
      });
      createSession(isoHostSess, {
        windows: [
          { name: "host-a", command: "sh -c 'printf \"\\nBENCH_HOST_A\\n\"; sleep 600'" },
          { name: "host-b", command: "sh -c 'printf \"\\nBENCH_HOST_B\\n\"; sleep 600'" },
        ],
      });
      createSession(isoForSess, {
        windows: [
          { name: "iso-a", command: "sh -c 'printf \"\\nBENCH_ISO_A\\n\"; sleep 600'" },
          { name: "iso-b", command: "sh -c 'printf \"\\nBENCH_ISO_B\\n\"; sleep 600'" },
        ],
      });

      const swA = (await resolveWindow(page, TMUX_SERVER, sameSess, "sw-a")).windowId;
      const swB = (await resolveWindow(page, TMUX_SERVER, sameSess, "sw-b")).windowId;
      const cs1 = (await resolveWindow(page, TMUX_SERVER, cs1Sess, "cs-1")).windowId;
      const cs2 = (await resolveWindow(page, TMUX_SERVER, cs2Sess, "cs-2")).windowId;
      const hostA = (await resolveWindow(page, TMUX_SERVER, isoHostSess, "host-a")).windowId;
      const hostB = (await resolveWindow(page, TMUX_SERVER, isoHostSess, "host-b")).windowId;
      const isoA = (await resolveWindow(page, TMUX_SERVER, isoForSess, "iso-a")).windowId;
      const isoB = (await resolveWindow(page, TMUX_SERVER, isoForSess, "iso-b")).windowId;

      setWindowOption(hostA, "@rk_win_layout", `h(tty,${isoA}/tty)`);
      setWindowOption(hostB, "@rk_win_layout", `h(tty,${isoB}/tty)`);

      // Warm up SPA + sidebar before timing.
      const sidebar = await gotoServerReady(page, TMUX_SERVER, sameSess);
      for (const grp of [sameSess, cs1Sess, cs2Sess, isoHostSess]) {
        const expand = sidebar.getByRole("button", { name: `Expand ${grp}`, exact: true });
        if (await expand.isVisible().catch(() => false)) {
          await expand.click();
        }
      }

      // 1) Same-session switch (20 trials)
      await page.goto(`${BASE}/${TMUX_SERVER}/${encodeURIComponent(swA)}`);
      await waitForMarkerInTerminal(page, swA, "BENCH_SW_A", READY_TIMEOUT);
      await runSidebarSwitchTrial(page, swB, swB, "BENCH_SW_B");
      await runSidebarSwitchTrial(page, swA, swA, "BENCH_SW_A");

      const sameSamples: number[] = [];
      let sameMasks = 0;
      for (let i = 0; i < SWITCH_TRIALS; i++) {
        const toB = i % 2 === 0;
        const targetId = toB ? swB : swA;
        const targetMarker = toB ? "BENCH_SW_B" : "BENCH_SW_A";
        const { ms, masked } = await runSidebarSwitchTrial(page, targetId, targetId, targetMarker);
        sameSamples.push(ms);
        if (masked) sameMasks += 1;
      }
      collectedMetrics.switch_same_session_ms = {
        ...percentiles(sameSamples),
        mask_rate: roundTo(sameMasks / SWITCH_TRIALS, 3),
      };

      // 2) Cross-session switch (20 trials)
      await runSidebarSwitchTrial(page, cs1, cs1, "BENCH_CS_1");
      await runSidebarSwitchTrial(page, cs2, cs2, "BENCH_CS_2");
      await runSidebarSwitchTrial(page, cs1, cs1, "BENCH_CS_1");

      const crossSamples: number[] = [];
      let crossMasks = 0;
      for (let i = 0; i < SWITCH_TRIALS; i++) {
        const to2 = i % 2 === 0;
        const targetId = to2 ? cs2 : cs1;
        const targetMarker = to2 ? "BENCH_CS_2" : "BENCH_CS_1";
        const { ms, masked } = await runSidebarSwitchTrial(page, targetId, targetId, targetMarker);
        crossSamples.push(ms);
        if (masked) crossMasks += 1;
      }
      collectedMetrics.switch_cross_session_ms = {
        ...percentiles(crossSamples),
        mask_rate: roundTo(crossMasks / SWITCH_TRIALS, 3),
      };

      // 3) Isolated / borrowed foreign tile switch (20 trials)
      await runSidebarSwitchTrial(page, hostA, isoA, "BENCH_ISO_A");
      await runSidebarSwitchTrial(page, hostB, isoB, "BENCH_ISO_B");
      await runSidebarSwitchTrial(page, hostA, isoA, "BENCH_ISO_A");

      const isoSamples: number[] = [];
      for (let i = 0; i < SWITCH_TRIALS; i++) {
        const toB = i % 2 === 0;
        const { ms } = await runSidebarSwitchTrial(
          page,
          toB ? hostB : hostA,
          toB ? isoB : isoA,
          toB ? "BENCH_ISO_B" : "BENCH_ISO_A",
        );
        isoSamples.push(ms);
      }
      collectedMetrics.switch_isolated_ms = percentiles(isoSamples);
    });
  }

  if (ONLY_SET.has("echo")) {
    test("workload: echo (idle, baseline, tax, under sibling flood)", async ({ browser }) => {
      const ts = Date.now();
      const idleSess = `bench-echo-idle-${ts}`;
      const catSess = `bench-echo-cat-${ts}`;
      const floodSess = `bench-echo-fl-${ts}`;
      for (const s of [idleSess, catSess, floodSess]) trackSession(s);

      // 1) Idle echo + pure tmux baseline (run `cat` inside a shell so C-c returns to prompt)
      createSession(idleSess, { windows: [{ name: "cat" }] });

      const idleCtx = await browser.newContext({
        viewport: { width: 1440, height: 900 },
        reducedMotion: "no-preference",
      });
      await idleCtx.addInitScript(INSTALL_SEND_STAMP);
      await idleCtx.addInitScript(INSTALL_RECV_STAMP);
      const idlePage = await idleCtx.newPage();
      await seedComposeStrip(idlePage, false);

      const idleWinId = (await resolveWindow(idlePage, TMUX_SERVER, idleSess, "cat")).windowId;
      const idlePaneId = paneIdForWindow(idleWinId);
      sendKeysToPane(idlePaneId, ["cat", "Enter"]);
      await idlePage.goto(`${BASE}/${TMUX_SERVER}/${encodeURIComponent(idleWinId)}`);
      await expect(idlePage.locator(".xterm-screen")).toBeVisible({ timeout: READY_TIMEOUT });
      await expect
        .poll(() => idlePage.evaluate((wid) => Boolean(window.__rkTerminals?.[wid]), idleWinId), {
          timeout: READY_TIMEOUT,
        })
        .toBe(true);

      await idlePage.locator("[role='application']").click();
      await idlePage.locator(".xterm-helper-textarea").focus();
      await idlePage.keyboard.press("Enter");
      await expect
        .poll(
          async () => {
            await idlePage.keyboard.press("w");
            return terminalBufferContains(idlePage, idleWinId, "w");
          },
          { timeout: 15_000, intervals: [250] },
        )
        .toBe(true);

      const idleSamples: number[] = [];
      const CHARS = ["x", "o"];
      for (let i = 0; i < ECHO_IDLE_TRIALS; i++) {
        await idlePage.keyboard.press("Enter");
        await idlePage.waitForTimeout(25);
        const timing = await measureEcho(idlePage, idleWinId, CHARS[i % 2], ECHO_DEADLINE_MS);
        idleSamples.push(timing.full);
      }
      await idleCtx.close();

      // Baseline pure-tmux echo
      sendKeysToPane(idlePaneId, ["C-c"]);
      await new Promise((r) => setTimeout(r, 150));
      sendKeysToPane(idlePaneId, ["cat", "Enter"]);
      await new Promise((r) => setTimeout(r, 400));

      const baseSamples: number[] = [];
      for (let i = 0; i < ECHO_IDLE_TRIALS; i++) {
        const ch = CHARS[i % 2];
        sendKeysToPane(idlePaneId, ["Enter"]);
        await new Promise((r) => setTimeout(r, 20));
        const t0 = performance.now();
        sendKeysToPane(idlePaneId, [ch]);
        let landed = false;
        const deadline = t0 + ECHO_DEADLINE_MS;
        while (performance.now() < deadline) {
          const lines = capturePane(idlePaneId).replace(/\n+$/, "").split("\n");
          const last = (lines[lines.length - 1] ?? "").replace(/\s+$/, "");
          if (last.endsWith(ch)) {
            landed = true;
            break;
          }
        }
        expect(landed, `tmux baseline echo timeout for ${ch}`).toBe(true);
        baseSamples.push(performance.now() - t0);
      }

      const idlePct = percentiles(idleSamples);
      const baseP50 = roundTo(percentile(baseSamples, 50), 2);
      collectedMetrics.echo_idle_ms = idlePct;
      collectedMetrics.echo_baseline_ms = baseP50;
      collectedMetrics.echo_tax_ms = roundTo(idlePct.p50 - baseP50, 2);

      // 2) Echo under sibling pane flood in a multi-tab split (sharing /ws/terminals)
      const siblingScript = path.join(benchTmpDir, "sibling-flood.mjs");
      fs.writeFileSync(
        siblingScript,
        [
          'const chunk = "\\x1b[36mBENCH_SIBLING_FLOOD 0123456789abcdef0123456789abcdef\\x1b[0m\\n".repeat(32);',
          "process.stdout.write(chunk);",
          "const timer = setInterval(() => process.stdout.write(chunk), 16);",
          "setTimeout(() => { clearInterval(timer); process.exit(0); }, 60000);",
        ].join("\n"),
      );

      createSession(catSess, { windows: [{ name: "echo-cat", command: "cat" }] });
      createSession(floodSess, {
        windows: [{ name: "echo-flood", command: ["node", siblingScript] }],
      });

      const floodCtx = await browser.newContext({
        viewport: { width: 1440, height: 900 },
        reducedMotion: "no-preference",
      });
      await floodCtx.addInitScript(INSTALL_SEND_STAMP);
      const floodPage = await floodCtx.newPage();
      await seedComposeStrip(floodPage, false);

      const catWinId = (await resolveWindow(floodPage, TMUX_SERVER, catSess, "echo-cat")).windowId;
      const floodWinId = (await resolveWindow(floodPage, TMUX_SERVER, floodSess, "echo-flood")).windowId;

      setWindowOption(catWinId, "@rk_win_layout", `h(tty,${floodWinId}/tty)`);
      await floodPage.goto(`${BASE}/${TMUX_SERVER}/${encodeURIComponent(catWinId)}`, {
        waitUntil: "domcontentloaded",
      });
      await waitForMarkerInTerminal(floodPage, floodWinId, "BENCH_SIBLING_FLOOD", READY_TIMEOUT);
      await expect
        .poll(() => floodPage.evaluate((wid) => Boolean(window.__rkTerminals?.[wid]), catWinId), {
          timeout: READY_TIMEOUT,
        })
        .toBe(true);

      const catPane = floodPage.getByTestId("surface-tile-tty");
      await catPane.locator("[role='application']").click();
      await catPane.locator(".xterm-helper-textarea").focus();
      await floodPage.keyboard.press("Enter");
      await expect
        .poll(
          async () => {
            await floodPage.keyboard.press("w");
            return terminalBufferContains(floodPage, catWinId, "w");
          },
          { timeout: 15_000, intervals: [250] },
        )
        .toBe(true);

      const underFloodSamples: number[] = [];
      for (let i = 0; i < ECHO_FLOOD_TRIALS; i++) {
        await floodPage.keyboard.press("Enter");
        await floodPage.waitForTimeout(25);
        const timing = await measureEcho(floodPage, catWinId, CHARS[i % 2], ECHO_DEADLINE_MS);
        underFloodSamples.push(timing.full);
      }
      collectedMetrics.echo_under_flood_ms = percentiles(underFloodSamples);

      await floodCtx.close();
      killSession(floodSess);
      killSession(catSess);
      killSession(idleSess);
    });
  }

  if (ONLY_SET.has("flood")) {
    test("workload: flood (20MB ANSI cat, 5s 60fps TUI)", async ({ browser }) => {
      const ts = Date.now();
      const catSess = `bench-flood-cat-${ts}`;
      const tuiSess = `bench-flood-tui-${ts}`;
      trackSession(catSess);
      trackSession(tuiSess);

      const flood20Path = path.join(benchTmpDir, "flood20mb.mjs");
      fs.writeFileSync(
        flood20Path,
        [
          'const line = "\\x1b[32m0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\\x1b[0m\\n";',
          "const batchLines = 256;",
          "const batch = line.repeat(batchLines);",
          `const batches = Math.ceil(${CAT_20MB_LINE_COUNT} / batchLines);`,
          "let i = 0;",
          "function writeMore() {",
          "  while (i < batches) {",
          "    i += 1;",
          "    if (!process.stdout.write(batch)) {",
          '      process.stdout.once("drain", writeMore);',
          "      return;",
          "    }",
          "  }",
          '  process.stdout.write("BENCH_CAT_20MB_DONE\\n");',
          "}",
          "writeMore();",
        ].join("\n"),
      );

      const tui5sPath = path.join(benchTmpDir, "tui5s.mjs");
      fs.writeFileSync(
        tui5sPath,
        [
          'const totalFrames = ' + TUI_FRAME_COUNT + ";",
          "let frame = 0;",
          "const bar = '#'.repeat(48);",
          "const timer = setInterval(() => {",
          "  frame += 1;",
          "  let out = '\\x1b[H';",
          "  for (let r = 0; r < 24; r++) {",
          "    const color = 31 + ((frame + r) % 6);",
          "    out += `\\x1b[${color}mBENCH_TUI_FRAME ${String(frame).padStart(3,'0')} row=${String(r).padStart(2,'0')} ${bar}\\x1b[0m\\x1b[K\\n`;",
          "  }",
          "  process.stdout.write(out);",
          "  if (frame >= totalFrames) {",
          "    clearInterval(timer);",
          "    process.stdout.write('\\nBENCH_TUI_5S_DONE\\n');",
          "  }",
          "}, 16);",
        ].join("\n"),
      );

      const ctx = await browser.newContext({
        viewport: { width: 1440, height: 900 },
        reducedMotion: "no-preference",
      });
      await ctx.addInitScript(INSTALL_BENCH_PAGE_OBSERVERS);
      const page = await ctx.newPage();
      await seedComposeStrip(page, false);
      const cdp = await attachBenchCdp(browser, page);

      const backendPid = resolveBackendPid();
      const tmuxPid = resolveTmuxServerPid();

      // 1) 20 MB cat flood
      createSession(catSess);
      const catWinId = (await resolveWindow(page, TMUX_SERVER, catSess)).windowId;
      await gotoWindow(page, TMUX_SERVER, catWinId);
      await expect
        .poll(() => page.evaluate((wid) => Boolean(window.__rkTerminals?.[wid]), catWinId), {
          timeout: READY_TIMEOUT,
        })
        .toBe(true);
      await page.locator("[role='application']").click();
      await page.locator(".xterm-helper-textarea").focus();
      await expect
        .poll(
          async () => {
            await page.keyboard.press("z");
            return terminalBufferContains(page, catWinId, "z");
          },
          { timeout: 15_000, intervals: [250] },
        )
        .toBe(true);
      await page.keyboard.press("Control+u");

      await page.evaluate(() => (window as unknown as { __rkBenchReset: () => void }).__rkBenchReset());
      const catStart = await cdp.snapshot();
      const daemonCpu0 = readProcCpuSeconds(backendPid);
      const tmuxCpu0 = readProcCpuSeconds(tmuxPid);
      const tCat0 = performance.now();

      await page.keyboard.type(`node ${flood20Path}\n`);
      await waitForMarkerInTerminal(page, catWinId, "BENCH_CAT_20MB_DONE", 90_000);
      await page.waitForTimeout(150);

      const wallMs = performance.now() - tCat0;
      const daemonCpu1 = readProcCpuSeconds(backendPid);
      const tmuxCpu1 = readProcCpuSeconds(tmuxPid);
      const catEnd = await cdp.snapshot();
      const catObs = await page.evaluate(() =>
        (window as unknown as { __rkBenchRead: () => { longTasks: number; rafDeltas: number[] } }).__rkBenchRead(),
      );

      const catWallSec = Math.max((catEnd.wallMs - catStart.wallMs) / 1000, 0.001);
      collectedMetrics.flood_cat_20mb = {
        wall_ms: roundTo(wallMs, 1),
        ws_kb: roundTo((catEnd.wsBytes - catStart.wsBytes) / 1024, 1),
        long_tasks: catObs.longTasks,
        raf_p99_ms: roundTo(
          catObs.rafDeltas.length > 0 ? percentile(catObs.rafDeltas, 99) : 0,
          2,
        ),
        daemon_cpu_pct: roundTo(((daemonCpu1 - daemonCpu0) / catWallSec) * 100, 1),
        tmux_cpu_pct: roundTo(((tmuxCpu1 - tmuxCpu0) / catWallSec) * 100, 1),
      };

      // 2) 5s 60fps TUI flood
      createSession(tuiSess);
      const tuiWinId = (await resolveWindow(page, TMUX_SERVER, tuiSess)).windowId;
      await gotoWindow(page, TMUX_SERVER, tuiWinId);
      await expect
        .poll(() => page.evaluate((wid) => Boolean(window.__rkTerminals?.[wid]), tuiWinId), {
          timeout: READY_TIMEOUT,
        })
        .toBe(true);
      await page.locator("[role='application']").click();
      await page.locator(".xterm-helper-textarea").focus();
      await expect
        .poll(
          async () => {
            await page.keyboard.press("z");
            return terminalBufferContains(page, tuiWinId, "z");
          },
          { timeout: 15_000, intervals: [250] },
        )
        .toBe(true);
      await page.keyboard.press("Control+u");

      await page.keyboard.type(`node ${tui5sPath}\n`);
      await waitForMarkerInTerminal(page, tuiWinId, "BENCH_TUI_FRAME", READY_TIMEOUT);

      await page.evaluate(() => (window as unknown as { __rkBenchReset: () => void }).__rkBenchReset());
      const tuiStart = await cdp.snapshot();
      await waitForMarkerInTerminal(page, tuiWinId, "BENCH_TUI_5S_DONE", 30_000);
      const tuiEnd = await cdp.snapshot();
      const tuiObs = await page.evaluate(() =>
        (window as unknown as { __rkBenchRead: () => { longTasks: number; rafDeltas: number[] } }).__rkBenchRead(),
      );

      const tuiWallSec = Math.max((tuiEnd.wallMs - tuiStart.wallMs) / 1000, 0.001);
      collectedMetrics.flood_tui_5s = {
        ws_kb: roundTo((tuiEnd.wsBytes - tuiStart.wsBytes) / 1024, 1),
        ws_msg_per_sec: roundTo((tuiEnd.wsFrames - tuiStart.wsFrames) / tuiWallSec, 1),
        renderer_cpu_pct: roundTo(
          ((tuiEnd.rendererCpuSec - tuiStart.rendererCpuSec) / tuiWallSec) * 100,
          1,
        ),
        main_thread_pct: roundTo(
          ((tuiEnd.taskDurationSec - tuiStart.taskDurationSec) / tuiWallSec) * 100,
          1,
        ),
        long_tasks: tuiObs.longTasks,
        raf_p99_ms: roundTo(
          tuiObs.rafDeltas.length > 0 ? percentile(tuiObs.rafDeltas, 99) : 0,
          2,
        ),
      };

      await ctx.close();
      killSession(catSess);
      killSession(tuiSess);
    });
  }
});
