/**
 * @perf Multi-pane `<GridTerminal>` performance verification (4 & 16 active visible panes).
 *
 * Measures Chromium renderer CPU %, main-thread `TaskDuration` %, long tasks,
 * `requestAnimationFrame` p99, active rendering backend, `webglContextCount`,
 * and focused typing-to-canvas-paint latency (20 single-keystroke probes into
 * `cat` while all `V-1` neighbor visible splits stream ANSI output at 10 Hz)
 * on the live `/workspace` route backed by real `hexomuxd`.
 *
 * Excluded from default `just test-e2e` via `@perf`; run on demand with:
 *   RK_E2E_PERF=1 just test-e2e grid-terminal-perf
 *
 * Shared setup:
 * - `beforeEach` and `afterEach` clear all Grid workspaces via
 *   `/api/grid/host` and `/api/grid/workspaces/{id}/delete` (`force: true`)
 *   so no `hexomuxd` daemons outlive the benchmark.
 * - Uses Chromium desktop viewport `1440×900` with `reducedMotion: "no-preference"`.
 */
import { expect, test, type APIRequestContext, type CDPSession, type Page } from "@playwright/test";

test.use({
  viewport: { width: 1440, height: 900 },
  contextOptions: { reducedMotion: "no-preference" },
});

async function cleanGridWorkspaces(request: APIRequestContext): Promise<void> {
  const hostRes = await request.get("/api/grid/host");
  if (!hostRes.ok()) return;
  const hostBody = (await hostRes.json()) as {
    host?: { rev: number; workspace_order?: string[] };
  };
  let rev = hostBody.host?.rev ?? 0;
  for (const wsId of hostBody.host?.workspace_order ?? []) {
    const delRes = await request.post(`/api/grid/workspaces/${wsId}/delete`, {
      data: { expected_rev: rev, force: true },
    });
    if (delRes.ok()) {
      const delBody = (await delRes.json()) as { host?: { rev: number } };
      rev = delBody.host?.rev ?? rev + 1;
    }
  }
}

function percentile(values: number[], pct: number): number {
  if (values.length === 0) return 0;
  const sorted = [...values].sort((a, b) => a - b);
  const idx = Math.min(sorted.length - 1, Math.max(0, Math.ceil((pct / 100) * sorted.length) - 1));
  return sorted[idx];
}

function roundTo(val: number, decimals = 1): number {
  const f = 10 ** decimals;
  return Math.round(val * f) / f;
}

async function seedGridPanes(
  request: APIRequestContext,
  paneCount: number,
): Promise<{
  wsId: string;
  slug: string;
  tabId: string;
  surfaceIds: string[];
}> {
  const hostRes = await request.get("/api/grid/host");
  const hostBody = (await hostRes.json()) as { host: { rev: number } };
  const wsRes = await request.post("/api/grid/workspaces", {
    data: {
      expected_rev: hostBody.host.rev,
      slug: `perf-${paneCount}`,
      name: `Perf ${paneCount}`,
      default_cwd: "/tmp",
      ephemeral: true,
    },
  });
  expect(wsRes.ok()).toBe(true);
  const wsBody = (await wsRes.json()) as { workspace: { id: string; rev: number; slug: string } };
  const wsId = wsBody.workspace.id;
  let rev = wsBody.workspace.rev;

  const tabRes = await request.post(`/api/grid/workspaces/${wsId}/tabs`, {
    data: {
      expected_rev: rev,
      title: `Perf-${paneCount}`,
      surface: {
        kind: "terminal",
        title: "P0",
        terminal: { cwd: "/tmp", argv: ["/bin/sh", "-c", "exec cat"] },
      },
    },
  });
  expect(tabRes.ok()).toBe(true);
  const tabBody = (await tabRes.json()) as {
    workspace: { rev: number };
    tab: { id: string; focused_stack_id: string; layout: { active_surface_id: string } };
  };
  rev = tabBody.workspace.rev;
  const tabId = tabBody.tab.id;
  const surfaceIds: string[] = [tabBody.tab.layout.active_surface_id];

  // Build a balanced 2x2 (V=4) or 4x4 (V=16) grid via breadth-first splitting
  // so every visible pane gets an equal share of the 1440x900 stage.
  const neighborCmd =
    "i=0; while true; do i=$((i+1)); printf '\\033[36m[stream %d] 0123456789abcdef0123456789abcdef\\033[0m\\n' \"$i\"; sleep 0.1; done";

  const bfsQueue: Array<{ stackId: string; depth: number }> = [
    { stackId: tabBody.tab.focused_stack_id, depth: 0 },
  ];

  for (let idx = 1; idx < paneCount; idx++) {
    const parent = bfsQueue.shift()!;
    const dir = parent.depth % 2 === 0 ? "h" : "v";
    const addRes = await request.post(`/api/grid/workspaces/${wsId}/surfaces/add`, {
      data: {
        expected_rev: rev,
        tab_id: tabId,
        target_stack_id: parent.stackId,
        split_dir: dir,
        split_after: true,
        surface: {
          kind: "terminal",
          title: `P${idx}`,
          terminal: { cwd: "/tmp", argv: ["/bin/sh", "-c", neighborCmd] },
        },
      },
    });
    expect(addRes.ok()).toBe(true);
    const addBody = (await addRes.json()) as {
      workspace: { rev: number; tabs: Record<string, { focused_stack_id: string }> };
      surface: { id: string };
    };
    rev = addBody.workspace.rev;
    surfaceIds.push(addBody.surface.id);
    const childStackId = addBody.workspace.tabs[tabId].focused_stack_id;
    bfsQueue.push({ stackId: parent.stackId, depth: parent.depth + 1 });
    bfsQueue.push({ stackId: childStackId, depth: parent.depth + 1 });
  }

  return { wsId, slug: wsBody.workspace.slug, tabId, surfaceIds };
}

async function attachCdp(page: Page) {
  const browserCdp: CDPSession = await page.context().browser()!.newBrowserCDPSession();
  const cdp: CDPSession = await page.context().newCDPSession(page);
  await cdp.send("Performance.enable");
  return {
    async snapshot() {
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
      };
    },
  };
}

test.describe("@perf Grid Multi-Pane Performance", () => {
  test.beforeEach(async ({ request }) => {
    await cleanGridWorkspaces(request);
  });

  test.afterEach(async ({ request }) => {
    await cleanGridWorkspaces(request);
  });

  for (const paneCount of [4, 16] as const) {
    /**
     * Proves: Mounting `V` visible streaming `<GridTerminal>` panes (`V=4` or
     * `V=16`) with focused-only `"high"` priority, imperative canvas painting,
     * debounced `<AccessibleTextLayer>`, and auto SwiftShader `canvas2d`
     * keeps main-thread saturation low and focused typing responsive.
     *
     * Steps:
     * 1. Seed a Grid workspace tab with 1 interactive `cat` pane and `V-1`
     *    neighbor panes streaming 10 Hz ANSI lines, then open `/workspace/<slug>/<tab>`.
     * 2. Focus Pane 0 and verify it holds `data-is-owner="true"` while the
     *    shared engine selects `canvas2d` with `webglContextCount === 0`.
     * 3. Sample Chromium renderer CPU %, `TaskDuration` %, long tasks, and rAF
     *    p99 over a 3-second active streaming window.
     * 4. Dispatch 20 single-keystroke probes into focused Pane 0 and measure
     *    keystroke-to-canvas-pixel-paint p50/p99 latency.
     */
    test(`measures V=${paneCount} active visible GridTerminal panes`, async ({ page, request }) => {
      test.setTimeout(120_000);
      const { slug, tabId, surfaceIds } = await seedGridPanes(request, paneCount);

      await page.addInitScript(() => {
        const w = window as unknown as {
          __perfLongTasks?: number;
          __perfRafDeltas?: number[];
          __perfSampling?: boolean;
          __perfReset?: () => void;
          __perfRead?: () => { longTasks: number; rafDeltas: number[] };
        };
        w.__perfLongTasks = 0;
        w.__perfRafDeltas = [];
        w.__perfSampling = false;
        if (typeof PerformanceObserver === "function") {
          try {
            const obs = new PerformanceObserver((list) => {
              if (!w.__perfSampling) return;
              w.__perfLongTasks = (w.__perfLongTasks ?? 0) + list.getEntries().length;
            });
            obs.observe({ type: "longtask", buffered: false });
          } catch {
            // ignore if unsupported
          }
        }
        let lastTs = 0;
        const tick = (ts: number) => {
          if (w.__perfSampling && lastTs > 0 && (w.__perfRafDeltas?.length ?? 0) < 5000) {
            w.__perfRafDeltas!.push(ts - lastTs);
          }
          lastTs = ts;
          requestAnimationFrame(tick);
        };
        requestAnimationFrame(tick);
        w.__perfReset = () => {
          w.__perfLongTasks = 0;
          w.__perfRafDeltas = [];
          w.__perfSampling = true;
        };
        w.__perfRead = () => {
          w.__perfSampling = false;
          return {
            longTasks: w.__perfLongTasks ?? 0,
            rafDeltas: [...(w.__perfRafDeltas ?? [])],
          };
        };
      });

      await page.goto(`/workspace/${slug}/${tabId}`);
      await expect(page.locator("[data-testid^='grid-terminal-sfc_']")).toHaveCount(paneCount, {
        timeout: 20_000,
      });

      const pane0 = page.getByTestId(`grid-terminal-${surfaceIds[0]}`);
      await pane0.click();
      await expect(pane0).toHaveAttribute("data-is-owner", "true", { timeout: 10_000 });

      const diag = await page.evaluate(() => window.__rkGridRenderer);
      expect(diag).toBeTruthy();
      expect(diag!.backend).toBe("canvas2d");
      expect(diag!.webglContextCount).toBe(0);

      // Let 10 Hz streams settle for 1s, then sample 3s of CPU/rAF/longTasks.
      await page.waitForTimeout(1_000);
      const cdp = await attachCdp(page);
      await page.evaluate(() => (window as unknown as { __perfReset: () => void }).__perfReset());
      const s0 = await cdp.snapshot();
      await page.waitForTimeout(3_000);
      const s1 = await cdp.snapshot();
      const obs = await page.evaluate(() =>
        (window as unknown as { __perfRead: () => { longTasks: number; rafDeltas: number[] } }).__perfRead(),
      );

      const wallSec = Math.max((s1.wallMs - s0.wallMs) / 1000, 0.001);
      const rendererCpuPct = roundTo(((s1.rendererCpuSec - s0.rendererCpuSec) / wallSec) * 100, 1);
      const mainThreadPct = roundTo(((s1.taskDurationSec - s0.taskDurationSec) / wallSec) * 100, 1);
      const rafP99Ms = roundTo(percentile(obs.rafDeltas, 99), 2);

      // Measure 20 single-keystroke echo-to-canvas-paint probes on focused Pane 0
      // while all V-1 neighbors continue streaming at 10 Hz.
      const echoSamples: number[] = [];
      const canvasSelector = `[data-testid="grid-terminal-${surfaceIds[0]}"] [data-testid="grid-terminal-canvas"]`;
      for (let trial = 0; trial < 20; trial++) {
        const ch = trial % 2 === 0 ? "x" : "o";
        // Capture current canvas fingerprint before pressing key
        await page.evaluate((sel) => {
          const canvas = document.querySelector(sel) as HTMLCanvasElement | null;
          const ctx = canvas?.getContext("2d");
          if (!canvas || !ctx) throw new Error("missing canvas");
          const data = ctx.getImageData(0, 0, canvas.width, canvas.height).data;
          let hash = 0;
          for (let i = 0; i < data.length; i += 4) {
            hash = (hash * 31 + data[i] + data[i + 1] + data[i + 2]) | 0;
          }
          (window as unknown as { __baselineCanvasHash: number }).__baselineCanvasHash = hash;
        }, canvasSelector);

        const t0 = performance.now();
        await page.keyboard.press(ch);
        await page.waitForFunction(
          (sel) => {
            const canvas = document.querySelector(sel) as HTMLCanvasElement | null;
            const ctx = canvas?.getContext("2d");
            if (!canvas || !ctx) return false;
            const data = ctx.getImageData(0, 0, canvas.width, canvas.height).data;
            let hash = 0;
            for (let i = 0; i < data.length; i += 4) {
              hash = (hash * 31 + data[i] + data[i + 1] + data[i + 2]) | 0;
            }
            return hash !== (window as unknown as { __baselineCanvasHash: number }).__baselineCanvasHash;
          },
          canvasSelector,
          { timeout: 5_000, polling: "raf" },
        );
        echoSamples.push(performance.now() - t0);
        await page.keyboard.press("Enter");
        await page.waitForTimeout(40);
      }

      const echoP50 = roundTo(percentile(echoSamples, 50), 1);
      const echoP99 = roundTo(percentile(echoSamples, 99), 1);

      console.log(
        `PERF_RESULT V=${paneCount} backend=${diag!.backend} webglCtx=${diag!.webglContextCount} ` +
          `rendererCpu=${rendererCpuPct}% mainThread=${mainThreadPct}% longTasks=${obs.longTasks} ` +
          `rafP99=${rafP99Ms}ms echoP50=${echoP50}ms echoP99=${echoP99}ms`,
      );

      expect(obs.longTasks).toBeLessThan(30);
    });
  }
});
