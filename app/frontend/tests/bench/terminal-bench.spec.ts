/**
 * Unified terminal-stack benchmark suite (`just bench-terminal`).
 *
 * Excluded from `just test-e2e` and CI (`playwright.bench.config.ts` targets
 * `./tests/bench`). Measures browser workload groups gated by
 * `BENCH_ONLY`: `switch`, `echo`, `surface-echo`, `flood`, `board`, `surfaces`,
 * and individual `surfaces-1`/`surfaces-4`/`surfaces-9`/`surfaces-16` units.
 * Writes raw metrics JSON to `BENCH_BROWSER_OUT_JSON`.
 *
 * All subprocess calls use `execFileSync` with argument arrays and explicit
 * timeouts — never shell strings. Never touches live `xk serve` or user tmux
 * servers.
 */
import { test, expect, type Browser, type CDPSession, type Page } from "@playwright/test";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import https from "node:https";
import net from "node:net";
import os from "node:os";
import path from "node:path";

import { pinWindow, trackPin, unpinAll, unpinWindow } from "../e2e/_boards";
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
import type { SwitchTraceEvent, SwitchTraceNav } from "../../src/lib/switch-trace";
import { READY_TIMEOUT, gotoServerReady, gotoWindow, resolveWindow, seedComposeStrip } from "../e2e/_ready";
import {
  TMUX_SERVER,
  capturePane,
  createSession,
  killSession,
  listWindows,
  paneIdForWindow,
  sendKeysToPane,
  setWindowOption,
} from "../e2e/_tmux";
import {
  buildCanonicalSurfaceLayout,
  evaluateSurfaceHealth,
  type SurfaceFailure,
  type SurfaceTileObservation,
} from "../../../../scripts/bench-surface-detector.mjs";

const EXEC_TIMEOUT_MS = 10_000;
const BENCH_VIEWPORT = { width: 1280, height: 800 } as const;
const BENCH_REDUCED_MOTION = "reduce" as const;
const SWITCH_TRIALS = 20;
const SWITCH_OUTLIER_THRESHOLD_MS = 500;
const SWITCH_OUTLIER_FRAME_LIMIT = 30;
const ECHO_IDLE_TRIALS = 30;
const ECHO_FLOOD_TRIALS = 25;
const ECHO_DEADLINE_MS = 5_000;
const BOARD_SCALE_COUNTS = [1, 4, 9, 16] as const;
const BOARD_SETTLE_MS = 2_000;
const BOARD_CPU_SAMPLE_MS = 4_000;
const SURFACES_SCALE_COUNTS = [1, 4, 9, 16] as const;
const SURFACES_IDLE_MS = 30_000;
const SURFACES_MIXED_MS = 60_000;
const SURFACES_NEIGHBOR_INTERVAL_MS = 250;
const SURFACES_MIXED_TRIALS = 80;
const SURFACES_MIXED_CADENCE_MS = 750;
const SURFACES_STRESS_FLOOD_TRIALS = 20;
const SURFACES_STRESS_REDRAW_FRAMES = 300;
const CAT_20MB_LINE_COUNT = 283_400; // ~20.97 MB of ANSI-styled 74B lines
const TUI_FRAME_COUNT = 300; // 5s at 60 Hz
const TERMINALS_WS_RE = /\/ws\/terminals(\?|$)/;
const TRACE_SWITCH = process.env.BENCH_TRACE_SWITCH === "1";
const SELF_CHECK_DETECTOR = process.env.BENCH_SELF_CHECK_DETECTOR === "1";

const ONLY_SET = new Set(
  (process.env.BENCH_ONLY ?? "switch,echo,flood,board")
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean),
);

const BASE = harnessOrigin();

type SwitchWorkloadName =
  | "switch_same_session"
  | "switch_cross_session"
  | "switch_isolated";

interface DistributionSummary extends Percentiles {
  n: number;
  min: number;
  max: number;
  gt_500ms: number;
  gt_1000ms: number;
  trials_ms: number[];
}

interface StageTimingSummary extends Percentiles {
  n: number;
  min: number;
  max: number;
  trials_ms: number[];
}

interface SwitchOutlierFrame {
  rel_ms: number;
  dir: "send" | "recv";
  kind: string;
  bytes?: number;
  stream_id?: number;
  summary: string;
}

interface SwitchOutlier {
  workload: SwitchWorkloadName;
  trial: number;
  target_window_id: string;
  duration_ms: number;
  frames: SwitchOutlierFrame[];
}

interface SwitchMetrics extends DistributionSummary {
  mask_rate: number;
  write_complete_ms?: StageTimingSummary;
  raf_wait_ms?: StageTimingSummary;
}

interface SwitchIsolatedMetrics extends DistributionSummary {
  write_complete_ms?: StageTimingSummary;
  raf_wait_ms?: StageTimingSummary;
}

interface ClockAlignmentSample {
  offsetMs: number;
  rttMs: number;
  uncertaintyMs: number;
  seq?: number;
  measuredAtMonoMs?: number;
}

interface SwitchTraceTrialRecord {
  workload: SwitchWorkloadName;
  trial: number;
  target_window_id: string;
  target_term_window_id: string;
  duration_ms: number;
  write_complete_ms?: number;
  raf_wait_ms?: number;
  nav: SwitchTraceNav | null;
  events: SwitchTraceEvent[];
}

interface SwitchTracesPayload {
  clock_alignment: {
    node_to_browser: ClockAlignmentSample | null;
    browser_to_backend: ClockAlignmentSample | null;
  };
  trials: SwitchTraceTrialRecord[];
}

interface TransportSummary {
  observed_relay: "mux" | "legacy" | "mixed" | "unknown";
  observed_encoding: "zstd" | "none" | "mixed" | "unknown";
  terminals_sockets: number;
  opened_mux_true: number;
  opened_mux_false: number;
  hello_zstd_sockets: number;
}

interface BoardScaleEntry {
  panes: number;
  paint_all_ms: number;
  daemon_rss_mb: number;
  attach_procs: number;
  pty_fds: number;
  renderer_cpu_pct: number;
  ws_msg_per_sec: number;
  ws_kb_per_sec: number;
  webgl_count: number;
  dom_fallback_count: number;
}

interface SurfaceRendererEntry {
  tile_index: number;
  leaf_id: string;
  window_id: string;
  renderer: "webgl" | "canvas" | "unknown";
}

interface SurfaceNeighborSummary {
  tile_index: number;
  leaf_id: string;
  window_id: string;
  expected_updates: number;
  observed_updates: number;
  missing_markers: number;
  p50: number;
  p95: number;
  p99: number;
  max: number;
}

interface SurfacesScaleEntry {
  surfaces: number;
  focus_tile_index: number;
  cold_open_ms: number;
  daemon_rss_mb: number;
  attach_procs: number;
  pty_fds: number;
  webgl_count: number;
  canvas_count: number;
  dom_fallback_count: number;
  webgl_context_losses: number;
  renderer_by_tile: SurfaceRendererEntry[];
  idle: {
    duration_ms: number;
    renderer_cpu_pct: number;
    main_thread_pct: number;
    ws_msg_per_sec: number;
    ws_kb_per_sec: number;
  };
  mixed: {
    duration_ms: number;
    renderer_cpu_pct: number;
    main_thread_pct: number;
    ws_msg_per_sec: number;
    ws_kb_per_sec: number;
    focused_echo_ms: DistributionSummary;
    worst_neighbor_update_p99_ms: number | null;
    total_missing_markers: number;
    clock_alignment: ClockAlignmentSample;
    neighbors: SurfaceNeighborSummary[];
  };
  valid: boolean;
  failures: SurfaceFailure[];
}

interface SurfacesStressFloodEntry {
  surfaces: number;
  focus_tile_index: number;
  flood_tile_index: number;
  duration_ms: number;
  focused_echo_ms: DistributionSummary;
  worst_neighbor_update_p99_ms: number | null;
  missing_markers: number;
  renderer_cpu_pct: number;
  main_thread_pct: number;
  ws_msg_per_sec: number;
  ws_kb_per_sec: number;
  long_tasks: number;
  raf_p99_ms: number;
  webgl_context_losses: number;
  valid: boolean;
  failures: SurfaceFailure[];
}

interface SurfacesStressRedrawEntry {
  surfaces: number;
  frames_per_tile: number;
  wall_ms: number;
  renderer_cpu_pct: number;
  main_thread_pct: number;
  long_tasks: number;
  raf_p99_ms: number;
  ws_msg_per_sec: number;
  ws_kb_per_sec: number;
  completed_tiles: number;
  webgl_context_losses: number;
  valid: boolean;
  failures: SurfaceFailure[];
}

interface SurfacesStressPayload {
  flooding_neighbor: SurfacesStressFloodEntry[];
  all_redraw: SurfacesStressRedrawEntry[];
}

interface BrowserMetrics {
  switch_same_session_ms?: SwitchMetrics;
  switch_cross_session_ms?: SwitchMetrics;
  switch_isolated_ms?: SwitchIsolatedMetrics;
  outliers?: SwitchOutlier[];
  switch_traces?: SwitchTracesPayload;
  transport?: TransportSummary;
  echo_idle_ms?: DistributionSummary;
  echo_baseline_ms?: number;
  echo_tax_ms?: number;
  echo_under_flood_ms?: DistributionSummary;
  surface_echo_idle_ms?: DistributionSummary;
  surface_echo_baseline_ms?: number;
  surface_echo_tax_ms?: number;
  surface_echo_under_flood_ms?: DistributionSummary;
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
  board_scale?: BoardScaleEntry[];
  surfaces_scale?: SurfacesScaleEntry[];
  surfaces_stress?: SurfacesStressPayload;
}

const collectedMetrics: BrowserMetrics = {};
const activeSessions = new Set<string>();
let benchTmpDir = "";

const transportTracker = {
  sockets: new Map<string, { sawHelloZstd: boolean; sawFrame: boolean }>(),
  openedMuxTrue: 0,
  openedMuxFalse: 0,
};

function recordTransportSocket(key: string): void {
  if (!transportTracker.sockets.has(key)) {
    transportTracker.sockets.set(key, { sawHelloZstd: false, sawFrame: false });
  }
}

function recordTransportFrame(key: string, opcode: number, payloadData: string): void {
  const sock = transportTracker.sockets.get(key) ?? { sawHelloZstd: false, sawFrame: false };
  sock.sawFrame = true;
  transportTracker.sockets.set(key, sock);
  if (opcode !== 1) return;
  try {
    const parsed: unknown = JSON.parse(payloadData);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return;
    const rec = parsed as Record<string, unknown>;
    if (rec.op === "hello" && rec.enc === "zstd") {
      sock.sawHelloZstd = true;
    } else if (rec.op === "opened") {
      if (rec.mux === true) transportTracker.openedMuxTrue += 1;
      else transportTracker.openedMuxFalse += 1;
    }
  } catch {
    // ignore non-JSON text frames
  }
}

function buildTransportSummary(): TransportSummary {
  let observedRelay: TransportSummary["observed_relay"] = "unknown";
  if (transportTracker.openedMuxTrue > 0 && transportTracker.openedMuxFalse === 0) {
    observedRelay = "mux";
  } else if (transportTracker.openedMuxFalse > 0 && transportTracker.openedMuxTrue === 0) {
    observedRelay = "legacy";
  } else if (transportTracker.openedMuxTrue > 0 && transportTracker.openedMuxFalse > 0) {
    observedRelay = "mixed";
  }

  let helloZstdSockets = 0;
  let plainSockets = 0;
  for (const sock of transportTracker.sockets.values()) {
    if (sock.sawHelloZstd) helloZstdSockets += 1;
    else if (sock.sawFrame) plainSockets += 1;
  }

  let observedEncoding: TransportSummary["observed_encoding"] = "unknown";
  if (helloZstdSockets > 0 && plainSockets === 0) {
    observedEncoding = "zstd";
  } else if (plainSockets > 0 && helloZstdSockets === 0) {
    observedEncoding = "none";
  } else if (helloZstdSockets > 0 && plainSockets > 0) {
    observedEncoding = "mixed";
  }

  return {
    observed_relay: observedRelay,
    observed_encoding: observedEncoding,
    terminals_sockets: transportTracker.sockets.size,
    opened_mux_true: transportTracker.openedMuxTrue,
    opened_mux_false: transportTracker.openedMuxFalse,
    hello_zstd_sockets: helloZstdSockets,
  };
}

function summarizeDistribution(samples: number[]): DistributionSummary {
  const trials = samples.map((v) => roundTo(v, 2));
  if (trials.length === 0) {
    return {
      p50: 0,
      p95: 0,
      p99: 0,
      n: 0,
      min: 0,
      max: 0,
      gt_500ms: 0,
      gt_1000ms: 0,
      trials_ms: [],
    };
  }
  return {
    ...percentiles(trials),
    n: trials.length,
    min: roundTo(Math.min(...trials), 2),
    max: roundTo(Math.max(...trials), 2),
    gt_500ms: trials.filter((v) => v > 500).length,
    gt_1000ms: trials.filter((v) => v > 1000).length,
    trials_ms: trials,
  };
}

function summarizeStageTimings(samples: number[]): StageTimingSummary | undefined {
  if (samples.length === 0) return undefined;
  const trials = samples.map((v) => roundTo(v, 2));
  return {
    ...percentiles(trials),
    n: trials.length,
    min: roundTo(Math.min(...trials), 2),
    max: roundTo(Math.max(...trials), 2),
    trials_ms: trials,
  };
}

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

function readDaemonRssMb(pid: number | null): number {
  if (!pid) return 0;
  if (process.platform === "linux") {
    try {
      const status = fs.readFileSync(`/proc/${pid}/status`, "utf8");
      const m = /^VmRSS:\s+(\d+)\s+kB/m.exec(status);
      return m ? roundTo(Number(m[1]) / 1024, 2) : 0;
    } catch {
      return 0;
    }
  }
  try {
    const out = execFileSync("ps", ["-o", "rss=", "-p", String(pid)], {
      encoding: "utf8",
      timeout: EXEC_TIMEOUT_MS,
    }).trim();
    const kb = Number(out);
    return Number.isFinite(kb) ? roundTo(kb / 1024, 2) : 0;
  } catch {
    return 0;
  }
}

function countChildTmuxAttachProcs(backendPid: number | null): number {
  if (!backendPid) return 0;
  if (process.platform === "linux") {
    let count = 0;
    try {
      for (const entry of fs.readdirSync("/proc")) {
        if (!/^\d+$/.test(entry)) continue;
        try {
          const stat = fs.readFileSync(`/proc/${entry}/stat`, "utf8");
          const rparen = stat.lastIndexOf(")");
          if (rparen === -1) continue;
          const fields = stat.slice(rparen + 2).trim().split(/\s+/);
          const ppid = Number(fields[1]);
          if (ppid !== backendPid) continue;
          const cmd = fs
            .readFileSync(`/proc/${entry}/cmdline`, "utf8")
            .split("\0")
            .filter(Boolean);
          const bin = path.basename(cmd[0] ?? "");
          if (
            bin === "tmux" &&
            !cmd.includes("-C") &&
            !cmd.includes("-CC") &&
            cmd.some((arg) => arg === "attach-session" || arg === "attach")
          ) {
            count += 1;
          }
        } catch {
          // process exited mid-scan
        }
      }
    } catch {
      return 0;
    }
    return count;
  }
  try {
    const out = execFileSync("pgrep", ["-P", String(backendPid), "-fl", "tmux"], {
      encoding: "utf8",
      timeout: EXEC_TIMEOUT_MS,
    });
    return out
      .split("\n")
      .filter((l) => /\battach(-session)?\b/.test(l) && !/\s-CC?\b/.test(l))
      .length;
  } catch {
    return 0;
  }
}

function countOpenPtyFds(backendPid: number | null): number {
  if (!backendPid) return 0;
  if (process.platform === "linux") {
    let count = 0;
    try {
      for (const fd of fs.readdirSync(`/proc/${backendPid}/fd`)) {
        try {
          const target = fs.readlinkSync(`/proc/${backendPid}/fd/${fd}`);
          if (target === "/dev/ptmx" || target.startsWith("/dev/pts/")) {
            count += 1;
          }
        } catch {
          // fd closed mid-scan
        }
      }
    } catch {
      return 0;
    }
    return count;
  }
  try {
    const out = execFileSync("lsof", ["-Fn", "-p", String(backendPid)], {
      encoding: "utf8",
      timeout: EXEC_TIMEOUT_MS,
    });
    return out
      .split("\n")
      .filter((l) => l === "n/dev/ptmx" || l.startsWith("n/dev/ttys"))
      .length;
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

let transportSessionSeq = 0;

async function attachTransportObserver(page: Page): Promise<() => Promise<void>> {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("Network.enable");
  const sessionTag = `s${++transportSessionSeq}`;
  const reqUrls = new Map<string, string>();
  cdp.on("Network.webSocketCreated", (e) => {
    reqUrls.set(e.requestId, e.url);
    if (TERMINALS_WS_RE.test(e.url)) {
      recordTransportSocket(`${sessionTag}:${e.requestId}`);
    }
  });
  cdp.on("Network.webSocketFrameReceived", (e) => {
    const url = reqUrls.get(e.requestId) ?? "";
    if (!TERMINALS_WS_RE.test(url)) return;
    recordTransportFrame(
      `${sessionTag}:${e.requestId}`,
      e.response.opcode,
      e.response.payloadData,
    );
  });
  return async () => {
    await cdp.detach().catch(() => {});
  };
}

async function measureNodeToBrowserAlignment(page: Page): Promise<ClockAlignmentSample> {
  let best: ClockAlignmentSample | null = null;
  for (let i = 0; i < 3; i++) {
    const t0 = performance.now();
    const browserNow = await page.evaluate(() => performance.now());
    const t1 = performance.now();
    const rttMs = Math.max(0, t1 - t0);
    const candidate: ClockAlignmentSample = {
      offsetMs: roundTo(browserNow - (t0 + t1) / 2, 3),
      rttMs: roundTo(rttMs, 3),
      uncertaintyMs: roundTo(rttMs / 2, 3),
    };
    if (!best || candidate.rttMs < best.rttMs) {
      best = candidate;
    }
  }
  return best ?? { offsetMs: 0, rttMs: 0, uncertaintyMs: 0 };
}

async function attachBenchCdp(browser: Browser, page: Page) {
  const browserCdp: CDPSession = await browser.newBrowserCDPSession();
  const cdp: CDPSession = await page.context().newCDPSession(page);
  await cdp.send("Performance.enable");
  await cdp.send("Network.enable");

  const sessionTag = `b${++transportSessionSeq}`;
  const reqUrls = new Map<string, string>();
  let wsFrames = 0;
  let wsBytes = 0;

  cdp.on("Network.webSocketCreated", (e) => {
    reqUrls.set(e.requestId, e.url);
    if (TERMINALS_WS_RE.test(e.url)) {
      recordTransportSocket(`${sessionTag}:${e.requestId}`);
    }
  });
  cdp.on("Network.webSocketFrameReceived", (e) => {
    const url = reqUrls.get(e.requestId) ?? "";
    if (!TERMINALS_WS_RE.test(url)) return;
    recordTransportFrame(
      `${sessionTag}:${e.requestId}`,
      e.response.opcode,
      e.response.payloadData,
    );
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

/**
 * Ephemeral loopback HTTPS -> HTTP reverse proxy used by the `board` workload
 * so `/board/<name>` runs on an `https:` origin (`plaintext === false` in
 * `board-page.tsx`), allowing all [1, 4, 9, 16] panes to stay unpaused and
 * mount live `TerminalClient` instances simultaneously without modifying
 * production code.
 */
async function startTlsProxy(
  targetPort: number,
  tmpDir: string,
): Promise<{ port: number; close: () => Promise<void> }> {
  const keyPath = path.join(tmpDir, "bench-proxy.key");
  const certPath = path.join(tmpDir, "bench-proxy.crt");
  execFileSync(
    "openssl",
    [
      "req",
      "-x509",
      "-newkey",
      "rsa:2048",
      "-nodes",
      "-keyout",
      keyPath,
      "-out",
      certPath,
      "-days",
      "1",
      "-subj",
      "/CN=127.0.0.1",
    ],
    { stdio: "ignore", timeout: EXEC_TIMEOUT_MS },
  );

  const server = https.createServer(
    {
      key: fs.readFileSync(keyPath),
      cert: fs.readFileSync(certPath),
    },
    (req, res) => {
      const upstream = http.request(
        {
          host: "127.0.0.1",
          port: targetPort,
          method: req.method,
          path: req.url,
          headers: req.headers,
        },
        (uRes) => {
          res.writeHead(uRes.statusCode ?? 502, uRes.headers);
          uRes.pipe(res);
        },
      );
      upstream.on("error", () => {
        if (!res.headersSent) res.writeHead(502);
        res.end();
      });
      req.pipe(upstream);
    },
  );

  server.on("upgrade", (req, socket, head) => {
    const upstream = net.connect(targetPort, "127.0.0.1", () => {
      const headerLines = [`${req.method} ${req.url} HTTP/${req.httpVersion}`];
      for (let i = 0; i < req.rawHeaders.length; i += 2) {
        headerLines.push(`${req.rawHeaders[i]}: ${req.rawHeaders[i + 1]}`);
      }
      upstream.write(`${headerLines.join("\r\n")}\r\n\r\n`);
      if (head.length > 0) upstream.write(head);
      socket.pipe(upstream);
      upstream.pipe(socket);
    });
    upstream.on("error", () => socket.destroy());
    socket.on("error", () => upstream.destroy());
  });

  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const addr = server.address();
  if (!addr || typeof addr === "string") {
    throw new Error("failed to bind TLS proxy");
  }
  return {
    port: addr.port,
    close: () => new Promise<void>((resolve) => server.close(() => resolve())),
  };
}

interface RawWsFrame {
  atMs: number;
  dir: "send" | "recv";
  kind: string;
  bytes?: number;
  streamId?: number;
  detail?: string;
}

interface SwitchWsTracer {
  snapshot: (trialStartNodeMs: number) => SwitchOutlierFrame[];
  detach: () => Promise<void>;
}

function decodeWsFrame(
  dir: "send" | "recv",
  opcode: number,
  payloadData: string,
  atMs: number,
): RawWsFrame {
  if (opcode === 1) {
    try {
      const parsed: unknown = JSON.parse(payloadData);
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
        const rec = parsed as Record<string, unknown>;
        const kind = typeof rec.op === "string" ? rec.op : "json";
        const streamId = typeof rec.id === "number" ? rec.id : undefined;
        const parts: string[] = [];
        const winId =
          typeof rec.windowId === "string"
            ? rec.windowId
            : typeof rec.window === "string"
              ? rec.window
              : undefined;
        if (winId) parts.push(winId);
        if (rec.isolate === true) parts.push("iso");
        if (typeof rec.code === "number") parts.push(String(rec.code));
        return {
          atMs,
          dir,
          kind,
          streamId,
          detail: parts.length > 0 ? parts.join(",") : undefined,
        };
      }
    } catch {
      // Fall through to raw text summary for non-JSON payloads.
    }
    return {
      atMs,
      dir,
      kind: "text",
      bytes: Buffer.byteLength(payloadData, "utf8"),
    };
  }
  const buf = Buffer.from(payloadData, "base64");
  if (buf.length >= 4) {
    return {
      atMs,
      dir,
      kind: "data",
      streamId: buf.readUInt32BE(0),
      bytes: buf.length - 4,
    };
  }
  return { atMs, dir, kind: "data", bytes: buf.length };
}

function formatOutlierFrame(frame: RawWsFrame, trialStartNodeMs: number): SwitchOutlierFrame {
  const relMs = roundTo(frame.atMs - trialStartNodeMs, 1);
  const sign = relMs >= 0 ? "+" : "";
  const streamTag = frame.streamId !== undefined ? `#${frame.streamId}` : "";
  let body = frame.kind;
  if (frame.kind === "data" && frame.bytes !== undefined) {
    body = `data(${frame.bytes}B)`;
  } else if (frame.detail) {
    body = `${frame.kind}(${frame.detail})`;
  } else if (frame.bytes !== undefined) {
    body = `${frame.kind}(${frame.bytes}B)`;
  }
  return {
    rel_ms: relMs,
    dir: frame.dir,
    kind: frame.kind,
    ...(frame.bytes !== undefined ? { bytes: frame.bytes } : {}),
    ...(frame.streamId !== undefined ? { stream_id: frame.streamId } : {}),
    summary: `${sign}${relMs}ms ${frame.dir} ${body}${streamTag}`,
  };
}

async function attachSwitchWsTracer(page: Page): Promise<SwitchWsTracer> {
  const cdp: CDPSession = await page.context().newCDPSession(page);
  await cdp.send("Network.enable");

  const sessionTag = `sw${++transportSessionSeq}`;
  const reqUrls = new Map<string, string>();
  const ring: RawWsFrame[] = [];

  const pushFrame = (frame: RawWsFrame) => {
    ring.push(frame);
    if (ring.length > SWITCH_OUTLIER_FRAME_LIMIT) {
      ring.shift();
    }
  };

  cdp.on("Network.webSocketCreated", (e) => {
    reqUrls.set(e.requestId, e.url);
    if (TERMINALS_WS_RE.test(e.url)) {
      recordTransportSocket(`${sessionTag}:${e.requestId}`);
    }
  });
  cdp.on("Network.webSocketFrameSent", (e) => {
    const url = reqUrls.get(e.requestId) ?? "";
    if (!TERMINALS_WS_RE.test(url)) return;
    pushFrame(decodeWsFrame("send", e.response.opcode, e.response.payloadData, performance.now()));
  });
  cdp.on("Network.webSocketFrameReceived", (e) => {
    const url = reqUrls.get(e.requestId) ?? "";
    if (!TERMINALS_WS_RE.test(url)) return;
    recordTransportFrame(
      `${sessionTag}:${e.requestId}`,
      e.response.opcode,
      e.response.payloadData,
    );
    pushFrame(decodeWsFrame("recv", e.response.opcode, e.response.payloadData, performance.now()));
  });

  return {
    snapshot: (trialStartNodeMs: number) =>
      ring.map((frame) => formatOutlierFrame(frame, trialStartNodeMs)),
    detach: async () => {
      await cdp.detach().catch(() => {});
    },
  };
}

function recordSwitchOutlier(
  outliers: SwitchOutlier[],
  workload: SwitchWorkloadName,
  trial: number,
  targetWindowId: string,
  durationMs: number,
  frames: SwitchOutlierFrame[],
): void {
  if (durationMs <= SWITCH_OUTLIER_THRESHOLD_MS) return;
  const entry: SwitchOutlier = {
    workload,
    trial,
    target_window_id: targetWindowId,
    duration_ms: roundTo(durationMs, 2),
    frames,
  };
  outliers.push(entry);
  const timeline = frames.map((f) => f.summary).join(", ");
  console.log(
    `[bench outlier] ${workload} trial=${trial} target=${targetWindowId} duration=${entry.duration_ms}ms: ${timeline || "(no /ws/terminals frames)"}`,
  );
}

async function runSidebarSwitchTrial(
  page: Page,
  wsTracer: SwitchWsTracer,
  targetRowWindowId: string,
  targetTermWindowId: string,
  targetMarker: string,
  traceEnabled = false,
): Promise<{
  ms: number;
  masked: boolean;
  frames: SwitchOutlierFrame[];
  traceSnap: {
    nav: SwitchTraceNav | null;
    events: SwitchTraceEvent[];
    writeCompleteMs?: number;
    rafWaitMs?: number;
  } | null;
}> {
  const row = page
    .locator("nav[aria-label='Groups']")
    .locator(`[data-window-id="${targetRowWindowId}"]`)
    .getByRole("button")
    .first();
  await expect(row).toBeVisible({ timeout: READY_TIMEOUT });

  if (traceEnabled) {
    await page.evaluate(() => {
      window.__rkSwitchTrace?.clear();
    });
  }

  // Stamp t0 and dispatch the row click in-page, then poll the target terminal
  // buffer on requestAnimationFrame in the same evaluation so Playwright
  // actionability checks and Node<->browser IPC do not add a measurement floor.
  const trialStartNodeMs = performance.now();
  const { ms, masked } = await page.evaluate(
    async ({ targetRowWindowId, targetTermWindowId, targetMarker, timeoutMs }) => {
      const nav = document.querySelector("nav[aria-label='Groups']");
      const rowEl = nav?.querySelector(
        `[data-window-id="${CSS.escape(targetRowWindowId)}"]`,
      );
      const btn =
        rowEl?.querySelector<HTMLButtonElement>(":scope > button") ??
        rowEl?.querySelector<HTMLButtonElement>("button");
      if (!btn) {
        throw new Error(`sidebar row button not found for ${targetRowWindowId}`);
      }

      let maskSeen = document.querySelector(".rk-window-switch-mask") !== null;
      const maskObs = new MutationObserver(() => {
        if (document.querySelector(".rk-window-switch-mask") !== null) {
          maskSeen = true;
        }
      });
      maskObs.observe(document.body, { childList: true, subtree: true, attributes: true });

      const t0 = performance.now();
      btn.click();

      const deadline = t0 + timeoutMs;
      const elapsed = await new Promise<number>((resolve, reject) => {
        const tick = () => {
          const term = window.__rkTerminals?.[targetTermWindowId];
          if (term) {
            const buf = term.buffer.active;
            for (let y = 0; y < buf.length; y++) {
              if ((buf.getLine(y)?.translateToString(true) ?? "").includes(targetMarker)) {
                resolve(performance.now() - t0);
                return;
              }
            }
          }
          if (performance.now() > deadline) {
            const keys = Object.keys(window.__rkTerminals ?? {});
            const curBuf = term
              ? Array.from({ length: Math.min(term.buffer.active.length, 6) }, (_, y) =>
                  term.buffer.active.getLine(y)?.translateToString(true) ?? "",
                ).join(" | ")
              : "(no term)";
            reject(
              new Error(
                `timeout waiting for marker ${targetMarker} in ${targetTermWindowId} (url=${location.pathname}, reg=[${keys.join(",")}], buf=${JSON.stringify(curBuf)})`,
              ),
            );
            return;
          }
          requestAnimationFrame(tick);
        };
        requestAnimationFrame(tick);
      }).finally(() => {
        maskObs.disconnect();
      });

      return { ms: elapsed, masked: maskSeen };
    },
    { targetRowWindowId, targetTermWindowId, targetMarker, timeoutMs: READY_TIMEOUT },
  );

  // Snapshot the WS frame window immediately upon paint before post-trial
  // settle waits so later frames do not leak into an outlier's timeline.
  const frames = ms > SWITCH_OUTLIER_THRESHOLD_MS ? wsTracer.snapshot(trialStartNodeMs) : [];

  // Ensure any switch mask has settled and SSE has confirmed the target window
  // as active before starting the next trial (otherwise rapid alternating
  // clicks race the previous switch's in-flight SSE snapshot and trigger URL
  // writeback bounce).
  await expect(page.locator(".rk-window-switch-mask")).toHaveCount(0, {
    timeout: READY_TIMEOUT,
  });
  await expect(row).toHaveAttribute("aria-current", "page", {
    timeout: READY_TIMEOUT,
  });

  let traceSnap: {
    nav: SwitchTraceNav | null;
    events: SwitchTraceEvent[];
    writeCompleteMs?: number;
    rafWaitMs?: number;
  } | null = null;
  if (traceEnabled) {
    // Allow one rAF tick for `first_raf_observed` to commit after write completion.
    await page.evaluate(
      () => new Promise<void>((resolve) => requestAnimationFrame(() => resolve())),
    );
    traceSnap = await page.evaluate(
      ({ isBorrowed }) => {
        const snap = window.__rkSwitchTrace?.snapshot();
        if (!snap) return null;
        const nav = snap.navigations[0] ?? null;
        const writeCompleteMs = isBorrowed
          ? nav?.borrowedWriteCompleteMs
          : nav?.writeCompleteMs;
        const rafWaitMs = isBorrowed
          ? nav?.borrowedRafWaitMs
          : nav?.rafWaitMs;
        return {
          nav,
          events: snap.events,
          ...(typeof writeCompleteMs === "number" ? { writeCompleteMs } : {}),
          ...(typeof rafWaitMs === "number" ? { rafWaitMs } : {}),
        };
      },
      { isBorrowed: targetRowWindowId !== targetTermWindowId },
    );
  }

  return { ms, masked, frames, traceSnap };
}

test.describe("Terminal Benchmark Suite", () => {
  test.beforeAll(() => {
    benchTmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "rk-bench-scripts-"));
  });

  test.afterAll(async ({ request }) => {
    await unpinAll(request);
    for (const s of activeSessions) {
      killSession(s);
    }
    if (benchTmpDir) {
      fs.rmSync(benchTmpDir, { recursive: true, force: true });
    }
    collectedMetrics.transport = buildTransportSummary();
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

      // Emulate reduced motion for switch trials so document.startViewTransition
      // does not add the 180ms slide animation or pointer-dead window on top of
      // data-plane switch latency.
      await page.emulateMedia({ reducedMotion: "reduce" });
      const wsTracer = await attachSwitchWsTracer(page);
      const outliers: SwitchOutlier[] = [];
      const traceTrials: SwitchTraceTrialRecord[] = [];
      let nodeToBrowserAlign: ClockAlignmentSample | null = null;
      let browserToBackendAlign: ClockAlignmentSample | null = null;

      try {
        // Warm up SPA + sidebar before timing.
        const sidebar = await gotoServerReady(page, TMUX_SERVER, sameSess);
        for (const grp of [sameSess, cs1Sess, cs2Sess, isoHostSess]) {
          const expand = sidebar.getByRole("button", { name: `Expand ${grp}`, exact: true });
          if (await expand.isVisible().catch(() => false)) {
            await expand.click();
          }
        }

        // 1) Same-session switch (20 trials)
        await page.goto(
          `${BASE}/${TMUX_SERVER}/${encodeURIComponent(swA)}${TRACE_SWITCH ? "?trace=switch" : ""}`,
        );
        await waitForMarkerInTerminal(page, swA, "BENCH_SW_A", READY_TIMEOUT);
        await expect(
          page
            .locator("nav[aria-label='Groups']")
            .locator(`[data-window-id="${swA}"]`)
            .getByRole("button")
            .first(),
        ).toHaveAttribute("aria-current", "page", { timeout: READY_TIMEOUT });
        await runSidebarSwitchTrial(page, wsTracer, swB, swB, "BENCH_SW_B");
        await runSidebarSwitchTrial(page, wsTracer, swA, swA, "BENCH_SW_A");

        if (TRACE_SWITCH) {
          nodeToBrowserAlign = await measureNodeToBrowserAlignment(page);
          browserToBackendAlign = await page.evaluate(
            async () => (await window.__rkSwitchTrace?.syncBackendClock()) ?? null,
          );
        }

        const sameSamples: number[] = [];
        const sameWriteComplete: number[] = [];
        const sameRafWait: number[] = [];
        let sameMasks = 0;
        for (let i = 0; i < SWITCH_TRIALS; i++) {
          const toB = i % 2 === 0;
          const targetId = toB ? swB : swA;
          const targetMarker = toB ? "BENCH_SW_B" : "BENCH_SW_A";
          const { ms, masked, frames, traceSnap } = await runSidebarSwitchTrial(
            page,
            wsTracer,
            targetId,
            targetId,
            targetMarker,
            TRACE_SWITCH,
          );
          sameSamples.push(ms);
          if (masked) sameMasks += 1;
          if (traceSnap) {
            if (typeof traceSnap.writeCompleteMs === "number") {
              sameWriteComplete.push(traceSnap.writeCompleteMs);
            }
            if (typeof traceSnap.rafWaitMs === "number") {
              sameRafWait.push(traceSnap.rafWaitMs);
            }
            traceTrials.push({
              workload: "switch_same_session",
              trial: i + 1,
              target_window_id: targetId,
              target_term_window_id: targetId,
              duration_ms: roundTo(ms, 2),
              ...(typeof traceSnap.writeCompleteMs === "number"
                ? { write_complete_ms: roundTo(traceSnap.writeCompleteMs, 2) }
                : {}),
              ...(typeof traceSnap.rafWaitMs === "number"
                ? { raf_wait_ms: roundTo(traceSnap.rafWaitMs, 2) }
                : {}),
              nav: traceSnap.nav,
              events: traceSnap.events,
            });
          }
          recordSwitchOutlier(outliers, "switch_same_session", i + 1, targetId, ms, frames);
        }
        const sameWriteSummary = summarizeStageTimings(sameWriteComplete);
        const sameRafSummary = summarizeStageTimings(sameRafWait);
        collectedMetrics.switch_same_session_ms = {
          ...summarizeDistribution(sameSamples),
          mask_rate: roundTo(sameMasks / SWITCH_TRIALS, 3),
          ...(sameWriteSummary ? { write_complete_ms: sameWriteSummary } : {}),
          ...(sameRafSummary ? { raf_wait_ms: sameRafSummary } : {}),
        };

        // 2) Cross-session switch (20 trials)
        await runSidebarSwitchTrial(page, wsTracer, cs1, cs1, "BENCH_CS_1");
        await runSidebarSwitchTrial(page, wsTracer, cs2, cs2, "BENCH_CS_2");
        await runSidebarSwitchTrial(page, wsTracer, cs1, cs1, "BENCH_CS_1");

        const crossSamples: number[] = [];
        const crossWriteComplete: number[] = [];
        const crossRafWait: number[] = [];
        let crossMasks = 0;
        for (let i = 0; i < SWITCH_TRIALS; i++) {
          const to2 = i % 2 === 0;
          const targetId = to2 ? cs2 : cs1;
          const targetMarker = to2 ? "BENCH_CS_2" : "BENCH_CS_1";
          const { ms, masked, frames, traceSnap } = await runSidebarSwitchTrial(
            page,
            wsTracer,
            targetId,
            targetId,
            targetMarker,
            TRACE_SWITCH,
          );
          crossSamples.push(ms);
          if (masked) crossMasks += 1;
          if (traceSnap) {
            if (typeof traceSnap.writeCompleteMs === "number") {
              crossWriteComplete.push(traceSnap.writeCompleteMs);
            }
            if (typeof traceSnap.rafWaitMs === "number") {
              crossRafWait.push(traceSnap.rafWaitMs);
            }
            traceTrials.push({
              workload: "switch_cross_session",
              trial: i + 1,
              target_window_id: targetId,
              target_term_window_id: targetId,
              duration_ms: roundTo(ms, 2),
              ...(typeof traceSnap.writeCompleteMs === "number"
                ? { write_complete_ms: roundTo(traceSnap.writeCompleteMs, 2) }
                : {}),
              ...(typeof traceSnap.rafWaitMs === "number"
                ? { raf_wait_ms: roundTo(traceSnap.rafWaitMs, 2) }
                : {}),
              nav: traceSnap.nav,
              events: traceSnap.events,
            });
          }
          recordSwitchOutlier(outliers, "switch_cross_session", i + 1, targetId, ms, frames);
        }
        const crossWriteSummary = summarizeStageTimings(crossWriteComplete);
        const crossRafSummary = summarizeStageTimings(crossRafWait);
        collectedMetrics.switch_cross_session_ms = {
          ...summarizeDistribution(crossSamples),
          mask_rate: roundTo(crossMasks / SWITCH_TRIALS, 3),
          ...(crossWriteSummary ? { write_complete_ms: crossWriteSummary } : {}),
          ...(crossRafSummary ? { raf_wait_ms: crossRafSummary } : {}),
        };

        // 3) Isolated / borrowed foreign tile switch (20 trials)
        await runSidebarSwitchTrial(page, wsTracer, hostA, isoA, "BENCH_ISO_A");
        await runSidebarSwitchTrial(page, wsTracer, hostB, isoB, "BENCH_ISO_B");
        await runSidebarSwitchTrial(page, wsTracer, hostA, isoA, "BENCH_ISO_A");

        const isoSamples: number[] = [];
        const isoWriteComplete: number[] = [];
        const isoRafWait: number[] = [];
        for (let i = 0; i < SWITCH_TRIALS; i++) {
          const toB = i % 2 === 0;
          const targetRowId = toB ? hostB : hostA;
          const targetTermId = toB ? isoB : isoA;
          const { ms, frames, traceSnap } = await runSidebarSwitchTrial(
            page,
            wsTracer,
            targetRowId,
            targetTermId,
            toB ? "BENCH_ISO_B" : "BENCH_ISO_A",
            TRACE_SWITCH,
          );
          isoSamples.push(ms);
          if (traceSnap) {
            if (typeof traceSnap.writeCompleteMs === "number") {
              isoWriteComplete.push(traceSnap.writeCompleteMs);
            }
            if (typeof traceSnap.rafWaitMs === "number") {
              isoRafWait.push(traceSnap.rafWaitMs);
            }
            traceTrials.push({
              workload: "switch_isolated",
              trial: i + 1,
              target_window_id: targetRowId,
              target_term_window_id: targetTermId,
              duration_ms: roundTo(ms, 2),
              ...(typeof traceSnap.writeCompleteMs === "number"
                ? { write_complete_ms: roundTo(traceSnap.writeCompleteMs, 2) }
                : {}),
              ...(typeof traceSnap.rafWaitMs === "number"
                ? { raf_wait_ms: roundTo(traceSnap.rafWaitMs, 2) }
                : {}),
              nav: traceSnap.nav,
              events: traceSnap.events,
            });
          }
          recordSwitchOutlier(outliers, "switch_isolated", i + 1, targetTermId, ms, frames);
        }
        const isoWriteSummary = summarizeStageTimings(isoWriteComplete);
        const isoRafSummary = summarizeStageTimings(isoRafWait);
        collectedMetrics.switch_isolated_ms = {
          ...summarizeDistribution(isoSamples),
          ...(isoWriteSummary ? { write_complete_ms: isoWriteSummary } : {}),
          ...(isoRafSummary ? { raf_wait_ms: isoRafSummary } : {}),
        };
        if (outliers.length > 0) {
          collectedMetrics.outliers = outliers;
        }
        if (TRACE_SWITCH) {
          collectedMetrics.switch_traces = {
            clock_alignment: {
              node_to_browser: nodeToBrowserAlign,
              browser_to_backend: browserToBackendAlign,
            },
            trials: traceTrials,
          };
        }
      } finally {
        await wsTracer.detach();
      }
    });
  }

  if (ONLY_SET.has("echo")) {
    test("workload: echo (idle, baseline, tax, under sibling flood)", async ({ browser }) => {
      const ts = Date.now();
      const idleSess = `bench-echo-idle-${ts}`;
      const catSess = `bench-echo-cat-${ts}`;
      const floodSess = `bench-echo-fl-${ts}`;
      const floodBoard = `bef${String(ts).slice(-8)}`;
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
      const detachIdleObs = await attachTransportObserver(idlePage);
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

      const idlePct = summarizeDistribution(idleSamples);
      const baseP50 = roundTo(percentile(baseSamples, 50), 2);
      collectedMetrics.echo_idle_ms = idlePct;
      collectedMetrics.echo_baseline_ms = baseP50;
      collectedMetrics.echo_tax_ms = roundTo(idlePct.p50 - baseP50, 2);
      await detachIdleObs();

      // 2) Echo under sibling pane flood on one board (sharing /ws/terminals)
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
      const detachFloodObs = await attachTransportObserver(floodPage);
      await seedComposeStrip(floodPage, false);

      const catWinId = (await resolveWindow(floodPage, TMUX_SERVER, catSess, "echo-cat")).windowId;
      const floodWinId = (await resolveWindow(floodPage, TMUX_SERVER, floodSess, "echo-flood")).windowId;

      await pinWindow(floodPage.request, floodBoard, TMUX_SERVER, catWinId);
      trackPin({ board: floodBoard, server: TMUX_SERVER, windowId: catWinId });
      await pinWindow(floodPage.request, floodBoard, TMUX_SERVER, floodWinId);
      trackPin({ board: floodBoard, server: TMUX_SERVER, windowId: floodWinId });

      await floodPage.goto(`${BASE}/board/${floodBoard}`, { waitUntil: "domcontentloaded" });
      await waitForMarkerInTerminal(floodPage, floodWinId, "BENCH_SIBLING_FLOOD", READY_TIMEOUT);
      await expect
        .poll(() => floodPage.evaluate((wid) => Boolean(window.__rkTerminals?.[wid]), catWinId), {
          timeout: READY_TIMEOUT,
        })
        .toBe(true);

      const catPane = floodPage.locator('[role="group"][aria-label^="board pane echo-cat"]');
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
      collectedMetrics.echo_under_flood_ms = summarizeDistribution(underFloodSamples);

      await detachFloodObs();
      await floodCtx.close();
      await unpinWindow(idlePage.request, floodBoard, TMUX_SERVER, catWinId).catch(() => {});
      await unpinWindow(idlePage.request, floodBoard, TMUX_SERVER, floodWinId).catch(() => {});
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
        viewport: BENCH_VIEWPORT,
        reducedMotion: BENCH_REDUCED_MOTION,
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

  if (ONLY_SET.has("board")) {
    test("workload: board scaling (1, 4, 9, 16 panes)", async ({ browser, request }) => {
      const ts = Date.now();
      const sess = `bench-board-${ts}`;
      trackSession(sess);

      const maxPanes = BOARD_SCALE_COUNTS[BOARD_SCALE_COUNTS.length - 1];
      const winSpecs = Array.from({ length: maxPanes }, (_, idx) => {
        const tag = String(idx + 1).padStart(2, "0");
        return {
          name: `bp-${tag}`,
          command: `sh -c 'printf "\\nBENCH_BOARD_${tag}\\n"; sleep 600'`,
        };
      });
      createSession(sess, { windows: winSpecs });

      const wins = listWindows(sess);
      const ordered = winSpecs.map((ws, idx) => {
        const found = wins.find((w) => w.name === ws.name);
        expect(found?.windowId, `window ${ws.name}`).toBeTruthy();
        return {
          windowId: found!.windowId,
          marker: `BENCH_BOARD_${String(idx + 1).padStart(2, "0")}`,
        };
      });

      const tlsProxy = await startTlsProxy(harnessPort(), benchTmpDir);
      const backendPid = resolveBackendPid();
      const results: BoardScaleEntry[] = [];

      try {
        for (const paneCount of BOARD_SCALE_COUNTS) {
          const boardName = `bs${paneCount}_${String(ts).slice(-8)}`;
          const subset = ordered.slice(0, paneCount);
          for (const item of subset) {
            await pinWindow(request, boardName, TMUX_SERVER, item.windowId);
            trackPin({ board: boardName, server: TMUX_SERVER, windowId: item.windowId });
          }

          const ctx = await browser.newContext({
            viewport: { width: 1440, height: 900 },
            reducedMotion: "no-preference",
            ignoreHTTPSErrors: true,
          });
          const page = await ctx.newPage();
          const cdp = await attachBenchCdp(browser, page);

          const t0 = performance.now();
          await page.goto(`https://127.0.0.1:${tlsProxy.port}/board/${boardName}`, {
            waitUntil: "domcontentloaded",
          });
          await Promise.all(
            subset.map((item) =>
              waitForMarkerInTerminal(page, item.windowId, item.marker, 60_000),
            ),
          );
          const paintAllMs = performance.now() - t0;

          await page.waitForTimeout(BOARD_SETTLE_MS);
          const cpuStart = await cdp.snapshot();
          await page.waitForTimeout(BOARD_CPU_SAMPLE_MS);
          const cpuEnd = await cdp.snapshot();
          const cpuWallSec = Math.max((cpuEnd.wallMs - cpuStart.wallMs) / 1000, 0.001);

          const rendererCounts = await page.evaluate(() => {
            const reg = window.__rkRenderer ?? {};
            let webgl = 0;
            let dom = 0;
            for (const kind of Object.values(reg)) {
              if (kind === "webgl") webgl += 1;
              else if (kind === "canvas") dom += 1;
            }
            return { webgl, dom };
          });

          results.push({
            panes: paneCount,
            paint_all_ms: roundTo(paintAllMs, 1),
            daemon_rss_mb: readDaemonRssMb(backendPid),
            attach_procs: countChildTmuxAttachProcs(backendPid),
            pty_fds: countOpenPtyFds(backendPid),
            renderer_cpu_pct: roundTo(
              ((cpuEnd.rendererCpuSec - cpuStart.rendererCpuSec) / cpuWallSec) * 100,
              1,
            ),
            ws_msg_per_sec: roundTo((cpuEnd.wsFrames - cpuStart.wsFrames) / cpuWallSec, 1),
            ws_kb_per_sec: roundTo(
              (cpuEnd.wsBytes - cpuStart.wsBytes) / 1024 / cpuWallSec,
              1,
            ),
            webgl_count: rendererCounts.webgl,
            dom_fallback_count: rendererCounts.dom,
          });

          await ctx.close();
          for (const item of subset) {
            await unpinWindow(request, boardName, TMUX_SERVER, item.windowId).catch(() => {});
          }
        }
      } finally {
        await tlsProxy.close();
        killSession(sess);
      }

      collectedMetrics.board_scale = results;
    });
  }

  if (ONLY_SET.has("surface-echo")) {
    test("workload: surface-echo (idle, baseline, tax, 2-TTY SurfaceLayout sibling flood)", async ({
      browser,
    }) => {
      test.setTimeout(300_000);
      const ts = Date.now();
      const idleSess = `bench-secho-idle-${ts}`;
      const catSess = `bench-secho-cat-${ts}`;
      const floodSess = `bench-secho-fl-${ts}`;
      for (const s of [idleSess, catSess, floodSess]) trackSession(s);

      // 1) Idle echo + pure tmux baseline (run `cat` inside a shell so C-c returns to prompt)
      createSession(idleSess, { windows: [{ name: "cat" }] });

      const idleCtx = await browser.newContext({
        viewport: BENCH_VIEWPORT,
        reducedMotion: BENCH_REDUCED_MOTION,
      });
      await idleCtx.addInitScript(INSTALL_SEND_STAMP);
      await idleCtx.addInitScript(INSTALL_RECV_STAMP);
      const idlePage = await idleCtx.newPage();
      const detachIdleObs = await attachTransportObserver(idlePage);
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
      await detachIdleObs();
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

      const idlePct = summarizeDistribution(idleSamples);
      const baseP50 = roundTo(percentile(baseSamples, 50), 2);
      collectedMetrics.surface_echo_idle_ms = idlePct;
      collectedMetrics.surface_echo_baseline_ms = baseP50;
      collectedMetrics.surface_echo_tax_ms = roundTo(idlePct.p50 - baseP50, 2);

      // 2) Echo under sibling TTY flood on two real split TTY tiles in SurfaceLayout
      const siblingScript = path.join(benchTmpDir, "surface-sibling-flood.mjs");
      fs.writeFileSync(
        siblingScript,
        [
          'const chunk = "\\x1b[36mBENCH_SIBLING_FLOOD 0123456789abcdef0123456789abcdef\\x1b[0m\\n".repeat(32);',
          "process.stdout.write(chunk);",
          "const timer = setInterval(() => process.stdout.write(chunk), 16);",
          "setTimeout(() => { clearInterval(timer); process.exit(0); }, 90000);",
        ].join("\n"),
      );

      createSession(catSess, {
        windows: [{ name: "secho-cat", command: "sh -c 'printf \"\\nBENCH_SECHO_HOME\\n\"; exec cat'" }],
      });
      createSession(floodSess, {
        windows: [{ name: "secho-flood", command: ["node", siblingScript] }],
      });

      const floodCtx = await browser.newContext({
        viewport: BENCH_VIEWPORT,
        reducedMotion: BENCH_REDUCED_MOTION,
      });
      await floodCtx.addInitScript(INSTALL_SEND_STAMP);
      const floodPage = await floodCtx.newPage();
      const detachFloodObs = await attachTransportObserver(floodPage);
      await seedComposeStrip(floodPage, false);

      const catWinId = (await resolveWindow(floodPage, TMUX_SERVER, catSess, "secho-cat")).windowId;
      const floodWinId = (await resolveWindow(floodPage, TMUX_SERVER, floodSess, "secho-flood")).windowId;

      setWindowOption(catWinId, "@rk_win_layout", buildCanonicalSurfaceLayout([floodWinId]));

      await floodPage.goto(`${BASE}/${TMUX_SERVER}/${encodeURIComponent(catWinId)}`, {
        waitUntil: "domcontentloaded",
      });
      await waitForMarkerInTerminal(floodPage, catWinId, "BENCH_SECHO_HOME", READY_TIMEOUT);
      await waitForMarkerInTerminal(floodPage, floodWinId, "BENCH_SIBLING_FLOOD", READY_TIMEOUT);

      // Verify both split TTY tiles render visibly with non-overlapping bounds inside 1280x800
      const twoTileCheck = await floodPage.evaluate(
        ({ catWinId, floodWinId }) => {
          const leaves = [
            { tile_index: 0, leaf_id: "tty", window_id: catWinId, expected_marker: "BENCH_SECHO_HOME" },
            { tile_index: 1, leaf_id: `${floodWinId}/tty`, window_id: floodWinId, expected_marker: "BENCH_SIBLING_FLOOD" },
          ];
          return leaves.map((l) => {
            const el = document.querySelector(`[data-leaf-id="${CSS.escape(l.leaf_id)}"]`);
            const rect = el ? el.getBoundingClientRect() : null;
            const visible = Boolean(el && getComputedStyle(el).display !== "none");
            const term = window.__rkTerminals?.[l.window_id];
            let bufText = "";
            if (term) {
              const buf = term.buffer.active;
              const parts: string[] = [];
              for (let y = 0; y < buf.length; y++) {
                parts.push(buf.getLine(y)?.translateToString(true) ?? "");
              }
              bufText = parts.join("\n");
            }
            return {
              ...l,
              visible,
              rect: rect ? { x: rect.x, y: rect.y, width: rect.width, height: rect.height } : null,
              buffer_text: bufText,
            };
          });
        },
        { catWinId, floodWinId },
      );
      const twoTileHealth = evaluateSurfaceHealth({
        viewport: BENCH_VIEWPORT,
        tiles: twoTileCheck,
      });
      expect(twoTileHealth.valid, JSON.stringify(twoTileHealth.failures)).toBe(true);

      const homeTile = floodPage.locator('[data-leaf-id="tty"]');
      await homeTile.locator("[role='application']").click();
      await homeTile.locator(".xterm-helper-textarea").focus();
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
      collectedMetrics.surface_echo_under_flood_ms = summarizeDistribution(underFloodSamples);

      await detachFloodObs();
      await floodCtx.close();
      killSession(floodSess);
      killSession(catSess);
      killSession(idleSess);
    });
  }

  if (
    ONLY_SET.has("surfaces") ||
    SURFACES_SCALE_COUNTS.some((s) => ONLY_SET.has(`surfaces-${s}`)) ||
    SELF_CHECK_DETECTOR
  ) {
    const pad2 = (n: number) => String(n).padStart(2, "0");

    const resolveFocusIndex = (scale: number): number => {
      if (scale <= 1) return 0;
      const envIdx = process.env.BENCH_SURFACES_FOCUS_INDEX;
      if (envIdx !== undefined && envIdx !== "" && /^\d+$/.test(envIdx)) {
        return Number(envIdx) % scale;
      }
      const lbl = process.env.BENCH_LABEL ?? "";
      const roundMatch = /r(\d+)/i.exec(lbl);
      if (roundMatch) {
        const round = Number(roundMatch[1]);
        const positions = [0, 1 % scale, Math.min(scale - 1, Math.floor(scale / 2)), scale - 1];
        return positions[(round - 1) % positions.length];
      }
      let hash = 0;
      for (let i = 0; i < lbl.length; i++) hash = (hash * 31 + lbl.charCodeAt(i)) >>> 0;
      return hash % scale;
    };

    const writeSurfaceWorkerScript = (dir: string): string => {
      const workerPath = path.join(dir, "surface-worker.mjs");
      fs.writeFileSync(
        workerPath,
        [
          'import net from "node:net";',
          "const [sockPath, idxRaw] = process.argv.slice(2);",
          "const idx = Number(idxRaw);",
          'const pad2 = (n) => String(n).padStart(2, "0");',
          "let floodTimer = null;",
          "let redrawTimer = null;",
          "let echoActive = false;",
          "const onStdinData = () => {};",
          "const sock = net.createConnection(sockPath, () => {",
          "  process.stdout.write(`\\nBENCH_SURF_${pad2(idx)}_READY\\n`);",
          '  sock.write(JSON.stringify({ type: "ready", idx }) + "\\n");',
          "});",
          'let buf = "";',
          'sock.on("data", (chunk) => {',
          "  buf += chunk.toString('utf8');",
          "  let nl;",
          '  while ((nl = buf.indexOf("\\n")) !== -1) {',
          "    const line = buf.slice(0, nl).trim();",
          "    buf = buf.slice(nl + 1);",
          "    if (!line) continue;",
          "    const msg = JSON.parse(line);",
          '    if (msg.cmd === "cat") {',
          "      if (!echoActive) {",
          "        echoActive = true;",
          "        process.stdin.resume();",
          '        process.stdin.on("data", onStdinData);',
          "      }",
          '    } else if (msg.cmd === "stop_cat") {',
          "      if (echoActive) {",
          "        echoActive = false;",
          '        process.stdin.off("data", onStdinData);',
          "        process.stdin.pause();",
          "      }",
          '      sock.write(JSON.stringify({ type: "cat_stopped", idx }) + "\\n");',
          '    } else if (msg.cmd === "update") {',
          "      process.stdout.write(`BENCH_UPD_${pad2(idx)}_${msg.seq}\\n`);",
          '    } else if (msg.cmd === "flood_start") {',
          "      if (floodTimer) clearInterval(floodTimer);",
          '      const fchunk = "\\x1b[36mBENCH_SURF_FLOOD 0123456789abcdef0123456789abcdef\\x1b[0m\\n".repeat(32);',
          "      process.stdout.write(fchunk);",
          "      floodTimer = setInterval(() => process.stdout.write(fchunk), 16);",
          '    } else if (msg.cmd === "flood_stop") {',
          "      if (floodTimer) { clearInterval(floodTimer); floodTimer = null; }",
          '      sock.write(JSON.stringify({ type: "flood_stopped", idx }) + "\\n");',
          '    } else if (msg.cmd === "redraw") {',
          "      if (redrawTimer) clearInterval(redrawTimer);",
          "      const total = Number(msg.frames ?? 300);",
          "      const intervalMs = Number(msg.intervalMs ?? 16);",
          "      let frame = 0;",
          '      const bar = "#".repeat(48);',
          "      redrawTimer = setInterval(() => {",
          "        frame += 1;",
          '        let out = "\\x1b[H";',
          "        for (let r = 0; r < 24; r++) {",
          "          const color = 31 + ((frame + r) % 6);",
          "          out += `\\x1b[${color}mBENCH_SURF_REDRAW_${pad2(idx)} F${String(frame).padStart(3,'0')} row=${pad2(r)} ${bar}\\x1b[0m\\x1b[K\\n`;",
          "        }",
          "        process.stdout.write(out);",
          "        if (frame >= total) {",
          "          clearInterval(redrawTimer);",
          "          redrawTimer = null;",
          "          process.stdout.write(`\\nBENCH_SURF_REDRAW_DONE_${pad2(idx)}\\n`);",
          '          sock.write(JSON.stringify({ type: "redraw_done", idx }) + "\\n");',
          "        }",
          "      }, intervalMs);",
          '    } else if (msg.cmd === "marker") {',
          '      process.stdout.write(`\\n${msg.text}\\n`);',
          '    } else if (msg.cmd === "quit") {',
          "      if (floodTimer) clearInterval(floodTimer);",
          "      if (redrawTimer) clearInterval(redrawTimer);",
          "      process.exit(0);",
          "    }",
          "  }",
          "});",
          'sock.on("error", () => process.exit(0));',
          "setTimeout(() => process.exit(0), 600000);",
        ].join("\n"),
      );
      return workerPath;
    };

    const startSurfaceController = async (sockPath: string, expectedCount: number) => {
      try {
        fs.unlinkSync(sockPath);
      } catch {
        // ignore missing socket
      }
      const sockets = new Map<number, net.Socket>();
      const readyWaiters = new Set<() => void>();
      const eventWaiters: Array<(ev: { type: string; idx: number }) => void> = [];

      const server = net.createServer((socket) => {
        let buf = "";
        socket.on("data", (chunk) => {
          buf += chunk.toString("utf8");
          let nl: number;
          while ((nl = buf.indexOf("\n")) !== -1) {
            const line = buf.slice(0, nl).trim();
            buf = buf.slice(nl + 1);
            if (!line) continue;
            const msg = JSON.parse(line) as { type: string; idx: number };
            if (msg.type === "ready") {
              sockets.set(msg.idx, socket);
              if (sockets.size >= expectedCount) {
                for (const resolve of readyWaiters) resolve();
                readyWaiters.clear();
              }
            } else {
              for (const fn of [...eventWaiters]) fn(msg);
            }
          }
        });
      });

      await new Promise<void>((resolve) => server.listen(sockPath, resolve));

      const waitAllReady = (timeoutMs = 30_000) =>
        sockets.size >= expectedCount
          ? Promise.resolve()
          : new Promise<void>((resolve, reject) => {
              const t = setTimeout(() => {
                readyWaiters.delete(onDone);
                reject(new Error(`surface workers ready timeout (${sockets.size}/${expectedCount})`));
              }, timeoutMs);
              const onDone = () => {
                clearTimeout(t);
                resolve();
              };
              readyWaiters.add(onDone);
            });

      const send = (idx: number, cmd: Record<string, unknown>) => {
        const s = sockets.get(idx);
        if (!s) throw new Error(`missing worker socket for tile ${idx}`);
        s.write(`${JSON.stringify(cmd)}\n`);
      };

      const waitEvent = (type: string, count: number, timeoutMs = 30_000) =>
        new Promise<void>((resolve, reject) => {
          const seen = new Set<number>();
          const t = setTimeout(() => {
            const idx = eventWaiters.indexOf(handler);
            if (idx !== -1) eventWaiters.splice(idx, 1);
            reject(new Error(`timeout waiting for ${count} ${type} events (got ${seen.size})`));
          }, timeoutMs);
          const handler = (ev: { type: string; idx: number }) => {
            if (ev.type !== type) return;
            seen.add(ev.idx);
            if (seen.size >= count) {
              clearTimeout(t);
              const idx = eventWaiters.indexOf(handler);
              if (idx !== -1) eventWaiters.splice(idx, 1);
              resolve();
            }
          };
          eventWaiters.push(handler);
        });

      const close = async () => {
        for (const s of sockets.values()) {
          try {
            s.write(`${JSON.stringify({ cmd: "quit" })}\n`);
            s.destroy();
          } catch {
            // ignore
          }
        }
        await new Promise<void>((resolve) => server.close(() => resolve()));
        try {
          fs.unlinkSync(sockPath);
        } catch {
          // ignore
        }
      };

      return { waitAllReady, send, waitEvent, close };
    };

    const collectSurfaceObservations = async (
      page: Page,
      tiles: Array<{
        tile_index: number;
        leaf_id: string;
        window_id: string;
        expected_marker: string;
        is_focused?: boolean;
        is_flooding?: boolean;
        expected_updates?: number;
        observed_updates?: number;
        missing_markers?: number;
        expected_keys?: number;
        observed_keys?: number;
        completed_redraw?: boolean;
      }>,
    ): Promise<SurfaceTileObservation[]> => {
      const domTiles = await page.evaluate((specs) => {
        return specs.map((t) => {
          const el = document.querySelector(`[data-leaf-id="${CSS.escape(t.leaf_id)}"]`);
          const rect = el ? el.getBoundingClientRect() : null;
          const visible = Boolean(el && getComputedStyle(el).display !== "none");
          const term = window.__rkTerminals?.[t.window_id];
          let bufText = "";
          if (term) {
            const buf = term.buffer.active;
            const parts: string[] = [];
            for (let y = 0; y < buf.length; y++) {
              parts.push(buf.getLine(y)?.translateToString(true) ?? "");
            }
            bufText = parts.join("\n");
          }
          return {
            ...t,
            visible,
            rect: rect ? { x: rect.x, y: rect.y, width: rect.width, height: rect.height } : null,
            buffer_text: bufText,
          };
        });
      }, tiles);
      return domTiles;
    };

    const startInPageNeighborScan = async (
      page: Page,
      neighbors: Array<{ tile_index: number; window_id: string; prefix: string }>,
    ) => {
      await page.evaluate((specs) => {
        const w = window as unknown as {
          __rkSurfScanStop?: () => Record<number, Record<number, number>>;
        };
        const seen: Record<number, Record<number, number>> = {};
        for (const s of specs) seen[s.tile_index] = {};
        let running = true;
        const tick = () => {
          if (!running) return;
          const now = performance.now();
          for (const s of specs) {
            const term = window.__rkTerminals?.[s.window_id];
            if (!term) continue;
            const buf = term.buffer.active;
            const startY = Math.max(0, buf.length - 40);
            const map = seen[s.tile_index];
            for (let y = startY; y < buf.length; y++) {
              const line = buf.getLine(y)?.translateToString(true) ?? "";
              const pos = line.indexOf(s.prefix);
              if (pos === -1) continue;
              const tail = line.slice(pos + s.prefix.length);
              const m = /^(\d+)/.exec(tail);
              if (!m) continue;
              const seq = Number(m[1]);
              if (map[seq] === undefined) {
                map[seq] = now;
              }
            }
          }
          requestAnimationFrame(tick);
        };
        requestAnimationFrame(tick);
        w.__rkSurfScanStop = () => {
          running = false;
          return seen;
        };
      }, neighbors);
    };

    const stopInPageNeighborScan = async (
      page: Page,
    ): Promise<Record<number, Record<number, number>>> =>
      page.evaluate(() => {
        const w = window as unknown as {
          __rkSurfScanStop?: () => Record<number, Record<number, number>>;
        };
        return w.__rkSurfScanStop ? w.__rkSurfScanStop() : {};
      });

    for (const scale of SURFACES_SCALE_COUNTS) {
      if (!SELF_CHECK_DETECTOR && (ONLY_SET.has("surfaces") || ONLY_SET.has(`surfaces-${scale}`))) {
        test(`workload: surfaces-${scale} (${scale} real split TTY${scale === 1 ? "" : "s"} + stress)`, async ({
          browser,
        }) => {
          const ts = Date.now();
          const workerScript = writeSurfaceWorkerScript(benchTmpDir);
          const backendPid = resolveBackendPid();
          const CHARS = ["x", "o"];
          const sess = `bench-surf-${scale}-${ts}`;
          trackSession(sess);
          const sockPath = path.join(benchTmpDir, `surf-${scale}-${ts}.sock`);
          const ctrl = await startSurfaceController(sockPath, scale);

          const winSpecs = Array.from({ length: scale }, (_, idx) => ({
            name: `sf-${pad2(idx)}`,
            command: ["node", workerScript, sockPath, String(idx)],
          }));
          createSession(sess, { windows: winSpecs });

          const wins = listWindows(sess);
          const tiles = winSpecs.map((ws, idx) => {
            const found = wins.find((w) => w.name === ws.name);
            expect(found?.windowId, `window ${ws.name}`).toBeTruthy();
            return {
              tile_index: idx,
              windowId: found!.windowId,
              leafId: idx === 0 ? "tty" : `${found!.windowId}/tty`,
              marker: `BENCH_SURF_${pad2(idx)}_READY`,
            };
          });

          await ctrl.waitAllReady();
          const homeWinId = tiles[0].windowId;
          setWindowOption(
            homeWinId,
            "@rk_win_layout",
            buildCanonicalSurfaceLayout(tiles.slice(1).map((t) => t.windowId)),
          );

          const ctx = await browser.newContext({
            viewport: BENCH_VIEWPORT,
            reducedMotion: BENCH_REDUCED_MOTION,
          });
          await ctx.addInitScript(INSTALL_SEND_STAMP);
          await ctx.addInitScript(INSTALL_BENCH_PAGE_OBSERVERS);
          const page = await ctx.newPage();
          await seedComposeStrip(page, false);

          let webglLosses = 0;
          page.on("console", (msg) => {
            if (msg.text().includes("rk: xterm WebGL context lost")) {
              webglLosses += 1;
            }
          });
          const cdp = await attachBenchCdp(browser, page);

          try {
            // 1) Cold open through first correct visible marker on every surface
            const tOpen0 = performance.now();
            await page.goto(`${BASE}/${TMUX_SERVER}/${encodeURIComponent(homeWinId)}`, {
              waitUntil: "domcontentloaded",
            });
            await Promise.all(
              tiles.map((t) => waitForMarkerInTerminal(page, t.windowId, t.marker, 60_000)),
            );
            const coldOpenMs = performance.now() - tOpen0;

            // Allow per-frame staggered WebGL attachment (4/frame) to finish (~150ms for 16 tiles)
            await page.waitForTimeout(500);

            const rendererByTile: SurfaceRendererEntry[] = await page.evaluate((tileSpecs) => {
              const reg = window.__rkRenderer ?? {};
              return tileSpecs.map((t) => ({
                tile_index: t.tile_index,
                leaf_id: t.leafId,
                window_id: t.windowId,
                renderer: reg[t.windowId] ?? "unknown",
              }));
            }, tiles);
            const webglCount = rendererByTile.filter((r) => r.renderer === "webgl").length;
            const canvasCount = rendererByTile.filter((r) => r.renderer === "canvas").length;

            // Verify cold-open geometry, bounds, non-overlap, and unique initial markers
            const coldOpenObs = await collectSurfaceObservations(
              page,
              tiles.map((t) => ({
                tile_index: t.tile_index,
                leaf_id: t.leafId,
                window_id: t.windowId,
                expected_marker: t.marker,
              })),
            );
            const coldOpenHealth = evaluateSurfaceHealth({
              viewport: BENCH_VIEWPORT,
              tiles: coldOpenObs,
            });

            // 2) 30s idle phase
            const idleStart = await cdp.snapshot();
            await page.waitForTimeout(SURFACES_IDLE_MS);
            const idleEnd = await cdp.snapshot();
            const idleWallSec = Math.max((idleEnd.wallMs - idleStart.wallMs) / 1000, 0.001);

            const daemonRssMb = readDaemonRssMb(backendPid);
            const attachProcs = countChildTmuxAttachProcs(backendPid);
            const ptyFds = countOpenPtyFds(backendPid);

            // 3) 60s mixed phase (rotated focus + 250ms neighbor updates)
            const focusIdx = resolveFocusIndex(scale);
            const focusTile = tiles[focusIdx];
            const neighborTiles = tiles.filter((t) => t.tile_index !== focusIdx);

            ctrl.send(focusIdx, { cmd: "cat" });
            const focusLoc = page.locator(`[data-leaf-id="${focusTile.leafId}"]`);
            await focusLoc.locator("[role='application']").click();
            await focusLoc.locator(".xterm-helper-textarea").focus();
            await page.keyboard.press("Enter");
            await expect
              .poll(
                async () => {
                  await page.keyboard.press("w");
                  return terminalBufferContains(page, focusTile.windowId, "w");
                },
                { timeout: 15_000, intervals: [250] },
              )
              .toBe(true);

            const align = await measureNodeToBrowserAlignment(page);
            const emittedAt = new Map<number, Map<number, number>>();
            for (const n of neighborTiles) emittedAt.set(n.tile_index, new Map());

            await startInPageNeighborScan(
              page,
              neighborTiles.map((n) => ({
                tile_index: n.tile_index,
                window_id: n.windowId,
                prefix: `BENCH_UPD_${pad2(n.tile_index)}_`,
              })),
            );

            let neighborSeq = 0;
            let neighborTicker: ReturnType<typeof setInterval> | null = null;
            if (neighborTiles.length > 0) {
              neighborTicker = setInterval(() => {
                neighborSeq += 1;
                const emitMs = performance.now();
                for (const n of neighborTiles) {
                  emittedAt.get(n.tile_index)!.set(neighborSeq, emitMs);
                  ctrl.send(n.tile_index, { cmd: "update", seq: neighborSeq });
                }
              }, SURFACES_NEIGHBOR_INTERVAL_MS);
            }

            const mixedStart = await cdp.snapshot();
            const mixedEchoSamples: number[] = [];
            const mixedT0 = performance.now();
            for (let i = 0; i < SURFACES_MIXED_TRIALS; i++) {
              const targetAt = mixedT0 + i * SURFACES_MIXED_CADENCE_MS;
              const waitBefore = targetAt - performance.now();
              if (waitBefore > 0) await page.waitForTimeout(waitBefore);
              await page.keyboard.press("Enter");
              await page.waitForTimeout(25);
              const timing = await measureEcho(
                page,
                focusTile.windowId,
                CHARS[i % 2],
                ECHO_DEADLINE_MS,
              );
              mixedEchoSamples.push(timing.full);
            }
            const remainingMixedMs = SURFACES_MIXED_MS - (performance.now() - mixedT0);
            if (remainingMixedMs > 0) {
              await page.waitForTimeout(remainingMixedMs);
            }

            if (neighborTicker) clearInterval(neighborTicker);
            const mixedEnd = await cdp.snapshot();
            const focusMixedMarker = `BENCH_SURF_${pad2(focusIdx)}_MIXED_OK`;
            ctrl.send(focusIdx, { cmd: "marker", text: focusMixedMarker });
            await waitForMarkerInTerminal(page, focusTile.windowId, focusMixedMarker, 10_000).catch(
              () => {},
            );
            // Allow final WAN updates to reach browser buffer before stopping scanner
            await page.waitForTimeout(1_000);
            const observedMap = await stopInPageNeighborScan(page);
            const mixedWallSec = Math.max((mixedEnd.wallMs - mixedStart.wallMs) / 1000, 0.001);

            const neighborSummaries: SurfaceNeighborSummary[] = neighborTiles.map((n) => {
              const sent = emittedAt.get(n.tile_index)!;
              const obs = observedMap[n.tile_index] ?? {};
              const delays: number[] = [];
              let missing = 0;
              for (const [seq, emitNodeMs] of sent.entries()) {
                const frameBrowserMs = obs[seq];
                if (typeof frameBrowserMs === "number") {
                  delays.push(Math.max(0, roundTo(frameBrowserMs - (emitNodeMs + align.offsetMs), 2)));
                } else {
                  missing += 1;
                }
              }
              const pct = delays.length > 0 ? percentiles(delays) : { p50: 0, p95: 0, p99: 0 };
              return {
                tile_index: n.tile_index,
                leaf_id: n.leafId,
                window_id: n.windowId,
                expected_updates: sent.size,
                observed_updates: delays.length,
                missing_markers: missing,
                p50: pct.p50,
                p95: pct.p95,
                p99: pct.p99,
                max: delays.length > 0 ? roundTo(Math.max(...delays), 2) : 0,
              };
            });

            const worstNeighborP99 =
              neighborSummaries.length > 0
                ? roundTo(Math.max(...neighborSummaries.map((n) => n.p99)), 2)
                : null;
            const totalMissing = neighborSummaries.reduce((acc, n) => acc + n.missing_markers, 0);

            const mixedObsSpecs = tiles.map((t) => {
              const ns = neighborSummaries.find((n) => n.tile_index === t.tile_index);
              return {
                tile_index: t.tile_index,
                leaf_id: t.leafId,
                window_id: t.windowId,
                expected_marker:
                  t.tile_index === focusIdx
                    ? focusMixedMarker
                    : neighborSeq > 0
                      ? `BENCH_UPD_${pad2(t.tile_index)}_${neighborSeq}`
                      : t.marker,
                is_focused: t.tile_index === focusIdx,
                ...(t.tile_index === focusIdx
                  ? {
                      expected_keys: SURFACES_MIXED_TRIALS,
                      observed_keys: mixedEchoSamples.length,
                    }
                  : {
                      expected_updates: ns?.expected_updates ?? 0,
                      observed_updates: ns?.observed_updates ?? 0,
                      missing_markers: ns?.missing_markers ?? 0,
                    }),
              };
            });
            const mixedObservations = await collectSurfaceObservations(page, mixedObsSpecs);
            const mixedHealth = evaluateSurfaceHealth({
              viewport: BENCH_VIEWPORT,
              tiles: mixedObservations,
            });
            const combinedFailures = [...coldOpenHealth.failures, ...mixedHealth.failures];

            const scaleTarget = (collectedMetrics.surfaces_scale ??= []);
            const stressTarget = (collectedMetrics.surfaces_stress ??= {
              flooding_neighbor: [],
              all_redraw: [],
            });
            scaleTarget.push({
              surfaces: scale,
              focus_tile_index: focusIdx,
              cold_open_ms: roundTo(coldOpenMs, 1),
              daemon_rss_mb: daemonRssMb,
              attach_procs: attachProcs,
              pty_fds: ptyFds,
              webgl_count: webglCount,
              canvas_count: canvasCount,
              dom_fallback_count: canvasCount,
              webgl_context_losses: webglLosses,
              renderer_by_tile: rendererByTile,
              idle: {
                duration_ms: roundTo(idleEnd.wallMs - idleStart.wallMs, 0),
                renderer_cpu_pct: roundTo(
                  ((idleEnd.rendererCpuSec - idleStart.rendererCpuSec) / idleWallSec) * 100,
                  1,
                ),
                main_thread_pct: roundTo(
                  ((idleEnd.taskDurationSec - idleStart.taskDurationSec) / idleWallSec) * 100,
                  1,
                ),
                ws_msg_per_sec: roundTo((idleEnd.wsFrames - idleStart.wsFrames) / idleWallSec, 1),
                ws_kb_per_sec: roundTo(
                  (idleEnd.wsBytes - idleStart.wsBytes) / 1024 / idleWallSec,
                  1,
                ),
              },
              mixed: {
                duration_ms: roundTo(mixedEnd.wallMs - mixedStart.wallMs, 0),
                renderer_cpu_pct: roundTo(
                  ((mixedEnd.rendererCpuSec - mixedStart.rendererCpuSec) / mixedWallSec) * 100,
                  1,
                ),
                main_thread_pct: roundTo(
                  ((mixedEnd.taskDurationSec - mixedStart.taskDurationSec) / mixedWallSec) * 100,
                  1,
                ),
                ws_msg_per_sec: roundTo((mixedEnd.wsFrames - mixedStart.wsFrames) / mixedWallSec, 1),
                ws_kb_per_sec: roundTo(
                  (mixedEnd.wsBytes - mixedStart.wsBytes) / 1024 / mixedWallSec,
                  1,
                ),
                focused_echo_ms: summarizeDistribution(mixedEchoSamples),
                worst_neighbor_update_p99_ms: worstNeighborP99,
                total_missing_markers: totalMissing,
                clock_alignment: align,
                neighbors: neighborSummaries,
              },
              valid: combinedFailures.length === 0,
              failures: combinedFailures,
            });

            // 4a) Stress case: One flooding neighbor (scale >= 4)
            if (scale >= 4) {
              const floodIdx = (focusIdx + 1) % scale;
              const liveNeighbors = tiles.filter(
                (t) => t.tile_index !== focusIdx && t.tile_index !== floodIdx,
              );
              const floodEmittedAt = new Map<number, Map<number, number>>();
              for (const n of liveNeighbors) floodEmittedAt.set(n.tile_index, new Map());

              const lossesBeforeFlood = webglLosses;
              await startInPageNeighborScan(
                page,
                liveNeighbors.map((n) => ({
                  tile_index: n.tile_index,
                  window_id: n.windowId,
                  prefix: `BENCH_FUPD_${pad2(n.tile_index)}_`,
                })),
              );

              await page.evaluate(() =>
                (window as unknown as { __rkBenchReset: () => void }).__rkBenchReset(),
              );
              const fStart = await cdp.snapshot();
              ctrl.send(floodIdx, { cmd: "flood_start" });

              let fSeq = 0;
              const fTicker = setInterval(() => {
                fSeq += 1;
                const emitMs = performance.now();
                for (const n of liveNeighbors) {
                  floodEmittedAt.get(n.tile_index)!.set(fSeq, emitMs);
                  ctrl.send(n.tile_index, {
                    cmd: "marker",
                    text: `BENCH_FUPD_${pad2(n.tile_index)}_${fSeq}`,
                  });
                }
              }, SURFACES_NEIGHBOR_INTERVAL_MS);

              const floodEchoSamples: number[] = [];
              const fT0 = performance.now();
              for (let i = 0; i < SURFACES_STRESS_FLOOD_TRIALS; i++) {
                const targetAt = fT0 + i * SURFACES_MIXED_CADENCE_MS;
                const w = targetAt - performance.now();
                if (w > 0) await page.waitForTimeout(w);
                await page.keyboard.press("Enter");
                await page.waitForTimeout(25);
                const timing = await measureEcho(
                  page,
                  focusTile.windowId,
                  CHARS[i % 2],
                  ECHO_DEADLINE_MS,
                );
                floodEchoSamples.push(timing.full);
              }
              clearInterval(fTicker);
              const stopEv = ctrl.waitEvent("flood_stopped", 1);
              ctrl.send(floodIdx, { cmd: "flood_stop" });
              await stopEv;

              const fEnd = await cdp.snapshot();
              const fObs = await page.evaluate(() =>
                (
                  window as unknown as {
                    __rkBenchRead: () => { longTasks: number; rafDeltas: number[] };
                  }
                ).__rkBenchRead(),
              );
              const focusFloodMarker = `BENCH_SURF_${pad2(focusIdx)}_FLOOD_OK`;
              ctrl.send(focusIdx, { cmd: "marker", text: focusFloodMarker });
              await waitForMarkerInTerminal(page, focusTile.windowId, focusFloodMarker, 10_000).catch(
                () => {},
              );
              await page.waitForTimeout(1_000);
              const fObservedMap = await stopInPageNeighborScan(page);
              const fWallSec = Math.max((fEnd.wallMs - fStart.wallMs) / 1000, 0.001);

              const fNeighborP99s: number[] = [];
              let fMissing = 0;
              const fNeighborStats = new Map<
                number,
                { expected: number; observed: number; missing: number }
              >();
              for (const n of liveNeighbors) {
                const sent = floodEmittedAt.get(n.tile_index)!;
                const obs = fObservedMap[n.tile_index] ?? {};
                const delays: number[] = [];
                let missing = 0;
                for (const [seq, emitNodeMs] of sent.entries()) {
                  const frameBrowserMs = obs[seq];
                  if (typeof frameBrowserMs === "number") {
                    delays.push(
                      Math.max(0, roundTo(frameBrowserMs - (emitNodeMs + align.offsetMs), 2)),
                    );
                  } else {
                    missing += 1;
                  }
                }
                fMissing += missing;
                fNeighborStats.set(n.tile_index, {
                  expected: sent.size,
                  observed: delays.length,
                  missing,
                });
                if (delays.length > 0) {
                  fNeighborP99s.push(roundTo(percentile(delays, 99), 2));
                }
              }

              const floodObservations = await collectSurfaceObservations(
                page,
                tiles.map((t) => {
                  const st = fNeighborStats.get(t.tile_index);
                  return {
                    tile_index: t.tile_index,
                    leaf_id: t.leafId,
                    window_id: t.windowId,
                    expected_marker:
                      t.tile_index === floodIdx
                        ? "BENCH_SURF_FLOOD"
                        : t.tile_index === focusIdx
                          ? focusFloodMarker
                          : fSeq > 0
                            ? `BENCH_FUPD_${pad2(t.tile_index)}_${fSeq}`
                            : t.marker,
                    is_focused: t.tile_index === focusIdx,
                    is_flooding: t.tile_index === floodIdx,
                    ...(t.tile_index === focusIdx
                      ? {
                          expected_keys: SURFACES_STRESS_FLOOD_TRIALS,
                          observed_keys: floodEchoSamples.length,
                        }
                      : t.tile_index !== floodIdx
                        ? {
                            expected_updates: st?.expected ?? 0,
                            observed_updates: st?.observed ?? 0,
                            missing_markers: st?.missing ?? 0,
                          }
                        : {}),
                  };
                }),
              );
              const floodHealth = evaluateSurfaceHealth({
                viewport: BENCH_VIEWPORT,
                tiles: floodObservations,
              });

              stressTarget.flooding_neighbor.push({
                surfaces: scale,
                focus_tile_index: focusIdx,
                flood_tile_index: floodIdx,
                duration_ms: roundTo(fEnd.wallMs - fStart.wallMs, 0),
                focused_echo_ms: summarizeDistribution(floodEchoSamples),
                worst_neighbor_update_p99_ms:
                  fNeighborP99s.length > 0 ? Math.max(...fNeighborP99s) : null,
                missing_markers: fMissing,
                renderer_cpu_pct: roundTo(
                  ((fEnd.rendererCpuSec - fStart.rendererCpuSec) / fWallSec) * 100,
                  1,
                ),
                main_thread_pct: roundTo(
                  ((fEnd.taskDurationSec - fStart.taskDurationSec) / fWallSec) * 100,
                  1,
                ),
                ws_msg_per_sec: roundTo((fEnd.wsFrames - fStart.wsFrames) / fWallSec, 1),
                ws_kb_per_sec: roundTo((fEnd.wsBytes - fStart.wsBytes) / 1024 / fWallSec, 1),
                long_tasks: fObs.longTasks,
                raf_p99_ms: roundTo(
                  fObs.rafDeltas.length > 0 ? percentile(fObs.rafDeltas, 99) : 0,
                  2,
                ),
                webgl_context_losses: webglLosses - lossesBeforeFlood,
                valid: floodHealth.valid,
                failures: floodHealth.failures,
              });
            }

            // 4b) Stress case: All terminals redrawing together
            const stopCatEv = ctrl.waitEvent("cat_stopped", 1);
            ctrl.send(focusIdx, { cmd: "stop_cat" });
            await stopCatEv;

            const lossesBeforeRedraw = webglLosses;
            await page.evaluate(() =>
              (window as unknown as { __rkBenchReset: () => void }).__rkBenchReset(),
            );
            const rStart = await cdp.snapshot();
            const rT0 = performance.now();
            const redrawDoneEv = ctrl.waitEvent("redraw_done", scale, 60_000);
            for (const t of tiles) {
              ctrl.send(t.tile_index, {
                cmd: "redraw",
                frames: SURFACES_STRESS_REDRAW_FRAMES,
                intervalMs: 16,
              });
            }
            await redrawDoneEv;
            await Promise.all(
              tiles.map((t) =>
                waitForMarkerInTerminal(
                  page,
                  t.windowId,
                  `BENCH_SURF_REDRAW_DONE_${pad2(t.tile_index)}`,
                  30_000,
                ),
              ),
            );
            const rWallMs = performance.now() - rT0;
            const rEnd = await cdp.snapshot();
            const rObs = await page.evaluate(() =>
              (
                window as unknown as {
                  __rkBenchRead: () => { longTasks: number; rafDeltas: number[] };
                }
              ).__rkBenchRead(),
            );
            const rWallSec = Math.max((rEnd.wallMs - rStart.wallMs) / 1000, 0.001);

            const redrawObs = await collectSurfaceObservations(
              page,
              tiles.map((t) => ({
                tile_index: t.tile_index,
                leaf_id: t.leafId,
                window_id: t.windowId,
                expected_marker: `BENCH_SURF_REDRAW_DONE_${pad2(t.tile_index)}`,
              })),
            );
            const redrawHealth = evaluateSurfaceHealth({
              viewport: BENCH_VIEWPORT,
              tiles: redrawObs,
            });
            const completedTiles = redrawObs.filter((o) =>
              o.buffer_text.includes(`BENCH_SURF_REDRAW_DONE_${pad2(o.tile_index)}`),
            ).length;

            stressTarget.all_redraw.push({
              surfaces: scale,
              frames_per_tile: SURFACES_STRESS_REDRAW_FRAMES,
              wall_ms: roundTo(rWallMs, 1),
              renderer_cpu_pct: roundTo(
                ((rEnd.rendererCpuSec - rStart.rendererCpuSec) / rWallSec) * 100,
                1,
              ),
              main_thread_pct: roundTo(
                ((rEnd.taskDurationSec - rStart.taskDurationSec) / rWallSec) * 100,
                1,
              ),
              long_tasks: rObs.longTasks,
              raf_p99_ms: roundTo(
                rObs.rafDeltas.length > 0 ? percentile(rObs.rafDeltas, 99) : 0,
                2,
              ),
              ws_msg_per_sec: roundTo((rEnd.wsFrames - rStart.wsFrames) / rWallSec, 1),
              ws_kb_per_sec: roundTo((rEnd.wsBytes - rStart.wsBytes) / 1024 / rWallSec, 1),
              completed_tiles: completedTiles,
              webgl_context_losses: webglLosses - lossesBeforeRedraw,
              valid: redrawHealth.valid,
              failures: redrawHealth.failures,
            });
          } finally {
            await ctx.close();
            await ctrl.close();
            killSession(sess);
          }
        });
      }
    }

    if (SELF_CHECK_DETECTOR) {
      test("self-check: surface failure detector catches deliberately stalled and misrouted surfaces", async ({
        browser,
      }) => {
        test.setTimeout(120_000);
        const ts = Date.now();
        const scale = 4;
        const sess = `bench-surf-selftest-${ts}`;
        trackSession(sess);
        const sockPath = path.join(benchTmpDir, `surf-selftest-${ts}.sock`);
        const workerScript = writeSurfaceWorkerScript(benchTmpDir);
        const ctrl = await startSurfaceController(sockPath, scale);

        const winSpecs = Array.from({ length: scale }, (_, idx) => ({
          name: `st-${pad2(idx)}`,
          command: ["node", workerScript, sockPath, String(idx)],
        }));
        createSession(sess, { windows: winSpecs });
        const wins = listWindows(sess);
        const tiles = winSpecs.map((ws, idx) => {
          const found = wins.find((w) => w.name === ws.name);
          expect(found?.windowId, `window ${ws.name}`).toBeTruthy();
          return {
            tile_index: idx,
            windowId: found!.windowId,
            leafId: idx === 0 ? "tty" : `${found!.windowId}/tty`,
            marker: `BENCH_SURF_${pad2(idx)}_READY`,
          };
        });

        await ctrl.waitAllReady();
        setWindowOption(
          tiles[0].windowId,
          "@rk_win_layout",
          buildCanonicalSurfaceLayout(tiles.slice(1).map((t) => t.windowId)),
        );

        const ctx = await browser.newContext({
          viewport: BENCH_VIEWPORT,
          reducedMotion: BENCH_REDUCED_MOTION,
        });
        const page = await ctx.newPage();
        await seedComposeStrip(page, false);

        try {
          await page.goto(`${BASE}/${TMUX_SERVER}/${encodeURIComponent(tiles[0].windowId)}`, {
            waitUntil: "domcontentloaded",
          });
          await Promise.all(
            tiles.map((t) => waitForMarkerInTerminal(page, t.windowId, t.marker, 30_000)),
          );

          // Case A: Deliberately stalled neighbor (tile 3 receives 0 updates while tiles 1 & 2 update)
          const stalledIdx = 3;
          await startInPageNeighborScan(
            page,
            [1, 2, 3].map((idx) => ({
              tile_index: idx,
              window_id: tiles[idx].windowId,
              prefix: `BENCH_UPD_${pad2(idx)}_`,
            })),
          );
          for (let seq = 1; seq <= 8; seq++) {
            ctrl.send(1, { cmd: "update", seq });
            ctrl.send(2, { cmd: "update", seq });
            // tile 3 deliberately stalled
            await page.waitForTimeout(250);
          }
          await page.waitForTimeout(400);
          const obsMap = await stopInPageNeighborScan(page);
          const stalledObs = await collectSurfaceObservations(
            page,
            tiles.map((t) => ({
              tile_index: t.tile_index,
              leaf_id: t.leafId,
              window_id: t.windowId,
              expected_marker: t.marker,
              is_focused: t.tile_index === 0,
              ...(t.tile_index !== 0
                ? {
                    expected_updates: 8,
                    observed_updates: Object.keys(obsMap[t.tile_index] ?? {}).length,
                    missing_markers: 8 - Object.keys(obsMap[t.tile_index] ?? {}).length,
                  }
                : {}),
            })),
          );
          const stalledHealth = evaluateSurfaceHealth({
            viewport: BENCH_VIEWPORT,
            tiles: stalledObs,
          });
          expect(stalledHealth.valid).toBe(false);
          expect(
            stalledHealth.failures.some(
              (f) => f.kind === "stalled" && f.tile_index === stalledIdx,
            ),
          ).toBe(true);
          console.log(
            `[detector self-check] stalled: valid=${stalledHealth.valid} failures=${JSON.stringify(stalledHealth.failures)}`,
          );

          // Case B: Deliberately misrouted marker (tile 1 prints tile 2's unique marker)
          ctrl.send(1, { cmd: "marker", text: tiles[2].marker });
          await waitForMarkerInTerminal(page, tiles[1].windowId, tiles[2].marker, 10_000);
          const misroutedObs = await collectSurfaceObservations(
            page,
            tiles.map((t) => ({
              tile_index: t.tile_index,
              leaf_id: t.leafId,
              window_id: t.windowId,
              expected_marker: t.marker,
            })),
          );
          const misroutedHealth = evaluateSurfaceHealth({
            viewport: BENCH_VIEWPORT,
            tiles: misroutedObs,
          });
          expect(misroutedHealth.valid).toBe(false);
          expect(
            misroutedHealth.failures.some(
              (f) => f.kind === "misrouted" && f.tile_index === 1,
            ),
          ).toBe(true);
          console.log(
            `[detector self-check] misrouted: valid=${misroutedHealth.valid} failures=${JSON.stringify(misroutedHealth.failures)}`,
          );
        } finally {
          await ctx.close();
          await ctrl.close();
          killSession(sess);
        }
      });
    }
  }
});
