import { test, expect, type Page } from "@playwright/test";
import { isTerminalsSocket } from "./_harness";

/**
 * Connection-budget guard for pure Grid routes: `/ws/state` carries
 * host-global state/metrics and no route opens legacy SSE (`text/event-stream`)
 * or legacy `/ws/terminals` on `/` or `/workspace`.
 *
 * Shared setup: each test installs live WebSocket + response counters before
 * navigating to `/` or `/workspace`.
 */

function isStateSocket(url: string): boolean {
  return /\/ws\/state(\?|$)/.test(url);
}

function installCounters(page: Page) {
  let stateOpened = 0;
  let stateClosed = 0;
  let terminalsOpened = 0;
  let terminalsClosed = 0;
  const eventStreamResponses: string[] = [];
  page.on("websocket", (ws) => {
    const url = ws.url();
    if (isStateSocket(url)) {
      stateOpened++;
      ws.on("close", () => stateClosed++);
    } else if (isTerminalsSocket(url)) {
      terminalsOpened++;
      ws.on("close", () => terminalsClosed++);
    }
  });
  page.on("response", (res) => {
    const ct = res.headers()["content-type"] ?? "";
    if (ct.includes("text/event-stream")) eventStreamResponses.push(res.url());
  });
  return {
    stateSocketCount: () => stateOpened - stateClosed,
    terminalsSocketCount: () => terminalsOpened - terminalsClosed,
    eventStreamUrls: () => eventStreamResponses,
  };
}

test.describe("Connection budget — 1 /ws/state WS, zero SSE", () => {
  /**
   * Proves: the Host home (`/`) opens one `/ws/state` WebSocket, zero legacy
   * `/ws/terminals` sockets, and zero `text/event-stream` responses.
   *
   * Steps:
   * 1. Install counters and navigate to `/`.
   * 2. Wait for the `Host health` region.
   * 3. Assert `stateSocketCount() === 1`, `terminalsSocketCount() === 0`, and
   *    `eventStreamUrls()` is empty.
   */
  test("the Host home (/) holds one /ws/state WS, no terminals WS, and zero SSE", async ({
    page,
  }) => {
    test.setTimeout(30_000);
    const c = installCounters(page);
    await page.goto("/", { waitUntil: "domcontentloaded" });
    await expect(page.getByRole("region", { name: "Host health" })).toBeVisible({ timeout: 15_000 });
    await expect.poll(() => c.stateSocketCount(), { timeout: 5_000 }).toBe(1);
    expect(c.terminalsSocketCount(), "no legacy terminals WS on /").toBe(0);
    expect(c.eventStreamUrls(), "no text/event-stream responses").toEqual([]);
  });

  /**
   * Proves: the Grid workspace index (`/workspace`) opens one `/ws/state`
   * WebSocket, zero legacy `/ws/terminals` sockets, and zero SSE.
   *
   * Steps:
   * 1. Install counters and navigate to `/workspace`.
   * 2. Wait for `grid-sidebar` to render.
   * 3. Assert `stateSocketCount() === 1`, `terminalsSocketCount() === 0`, and
   *    `eventStreamUrls()` is empty.
   */
  test("the Grid workspace route (/workspace) holds one /ws/state WS, no legacy terminals WS, and zero SSE", async ({
    page,
  }) => {
    test.setTimeout(30_000);
    const c = installCounters(page);
    await page.goto("/workspace", { waitUntil: "domcontentloaded" });
    await expect(page.getByTestId("grid-sidebar")).toBeVisible({ timeout: 15_000 });
    await expect.poll(() => c.stateSocketCount(), { timeout: 5_000 }).toBe(1);
    expect(c.terminalsSocketCount(), "no legacy terminals WS on /workspace").toBe(0);
    expect(c.eventStreamUrls(), "no text/event-stream responses").toEqual([]);
  });
});
