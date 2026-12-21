import { test, expect, type Page } from "@playwright/test";
import { execFileSync } from "node:child_process";
import { terminalBufferContains } from "./_perf";
import { READY_TIMEOUT, gotoServerReady } from "./_ready";
import { TMUX_SERVER, createSession, killSession, listWindows, setWindowOption } from "./_tmux";

/**
 * Stale and reordered tab selection reversals: verifies that delayed or
 * out-of-order `POST /api/windows/:id/select` confirmations and rapid
 * `A -> B -> A` switches never roll back a newer user selection on either
 * home + borrowed (`@N/tty` isolated) tiles or plain same-session tabs, while
 * genuine external tmux window changes continue to move the active tab.
 *
 * Shared setup: creates isolated tmux sessions on the worktree e2e server in
 * `beforeAll` (`isoHostSess` with two home tabs borrowing foreign `@N/tty`
 * tiles from `isoForSess`, `sameSess` with three tabs printing distinct
 * terminal markers, and `crossSessA`/`crossSessB` running interactive shells
 * for cross-session rapid A->B->A, Back/Forward, keystroke routing, and
 * close/reconnect checks) and kills them in `afterAll`. Individual tests
 * intercept `POST /api/windows/:id/select` with `page.route` to inject
 * deterministic out-of-order delays, then remove the route on completion.
 * Assertions read real rendered terminal buffers via `window.__rkTerminals`
 * and real tmux `#{window_id}` / `capture-pane` state.
 */

const TS = Date.now();
const ISO_HOST_SESS = `e2e-rev-host-${TS}`;
const ISO_FOR_SESS = `e2e-rev-for-${TS}`;
const SAME_SESS = `e2e-rev-same-${TS}`;
const CROSS_A_SESS = `e2e-rev-xa-${TS}`;
const CROSS_B_SESS = `e2e-rev-xb-${TS}`;

let hostA = "";
let hostB = "";
let isoA = "";
let isoB = "";
let swA = "";
let swB = "";
let swC = "";
let crossA = "";
let crossB = "";
let crossTemp = "";

const TMUX_TIMEOUT_MS = 5_000;

function selectWindowExternally(windowId: string): void {
  execFileSync("tmux", ["-L", TMUX_SERVER, "select-window", "-t", windowId], {
    stdio: "ignore",
    timeout: TMUX_TIMEOUT_MS,
  });
}

function capturePaneText(windowId: string): string {
  return execFileSync(
    "tmux",
    ["-L", TMUX_SERVER, "capture-pane", "-p", "-t", windowId],
    { stdio: ["ignore", "pipe", "ignore"], timeout: TMUX_TIMEOUT_MS },
  ).toString();
}

function killWindowExternally(windowId: string): void {
  execFileSync("tmux", ["-L", TMUX_SERVER, "kill-window", "-t", windowId], {
    stdio: "ignore",
    timeout: TMUX_TIMEOUT_MS,
  });
}

function tmuxActiveWindow(session: string): string {
  return execFileSync(
    "tmux",
    ["-L", TMUX_SERVER, "display-message", "-p", "-t", `=${session}:`, "#{window_id}"],
    { stdio: ["ignore", "pipe", "ignore"], timeout: TMUX_TIMEOUT_MS },
  )
    .toString()
    .trim();
}

function urlFor(windowId: string): RegExp {
  return new RegExp(`/${TMUX_SERVER}/(?:%40|@)?${windowId.slice(1)}(\\?.*)?$`);
}

async function waitForTerminalMarker(
  page: Page,
  windowId: string,
  marker: string,
): Promise<void> {
  await expect
    .poll(() => terminalBufferContains(page, windowId, marker), { timeout: READY_TIMEOUT })
    .toBe(true);
}

test.describe("selection reversal prevention", () => {
  test.beforeAll(() => {
    createSession(ISO_FOR_SESS, {
      windows: [
        { name: "for-a", command: "sh -c 'printf \"\\nE2E_ISO_A_MARKER\\n\"; sleep 600'" },
        { name: "for-b", command: "sh -c 'printf \"\\nE2E_ISO_B_MARKER\\n\"; sleep 600'" },
      ],
    });
    const forWins = listWindows(ISO_FOR_SESS);
    isoA = forWins[0]!.windowId;
    isoB = forWins[1]!.windowId;

    createSession(ISO_HOST_SESS, {
      windows: [
        { name: "host-a", command: "sh -c 'printf \"\\nE2E_HOST_A_MARKER\\n\"; sleep 600'" },
        { name: "host-b", command: "sh -c 'printf \"\\nE2E_HOST_B_MARKER\\n\"; sleep 600'" },
      ],
    });
    const hostWins = listWindows(ISO_HOST_SESS);
    hostA = hostWins[0]!.windowId;
    hostB = hostWins[1]!.windowId;
    setWindowOption(hostA, "@rk_win_layout", `h(tty,${isoA}/tty)`);
    setWindowOption(hostB, "@rk_win_layout", `h(tty,${isoB}/tty)`);

    createSession(SAME_SESS, {
      windows: [
        { name: "sw-a", command: "sh -c 'printf \"\\nE2E_SW_A_MARKER\\n\"; sleep 600'" },
        { name: "sw-b", command: "sh -c 'printf \"\\nE2E_SW_B_MARKER\\n\"; sleep 600'" },
        { name: "sw-c", command: "sh -c 'printf \"\\nE2E_SW_C_MARKER\\n\"; sleep 600'" },
      ],
    });
    const sameWins = listWindows(SAME_SESS);
    swA = sameWins[0]!.windowId;
    swB = sameWins[1]!.windowId;
    swC = sameWins[2]!.windowId;

    createSession(CROSS_A_SESS, {
      windows: [
        { name: "xa-main", command: "sh -c 'printf \"\\nE2E_CROSS_A_MARKER\\n\"; exec cat'" },
      ],
    });
    crossA = listWindows(CROSS_A_SESS)[0]!.windowId;

    createSession(CROSS_B_SESS, {
      windows: [
        { name: "xb-main", command: "sh -c 'printf \"\\nE2E_CROSS_B_MARKER\\n\"; exec cat'" },
        { name: "xb-temp", command: "sh -c 'printf \"\\nE2E_CROSS_TEMP_MARKER\\n\"; exec cat'" },
      ],
    });
    const crossBWins = listWindows(CROSS_B_SESS);
    crossB = crossBWins[0]!.windowId;
    crossTemp = crossBWins[1]!.windowId;
  });

  test.afterAll(() => {
    killSession(ISO_HOST_SESS);
    killSession(ISO_FOR_SESS);
    killSession(SAME_SESS);
    killSession(CROSS_A_SESS);
    killSession(CROSS_B_SESS);
  });

  /**
   * Proves: Rapid A -> B -> A switching between home tabs with borrowed
   * (`@N/tty` isolated) tiles never rolls back to B when B's `selectWindow`
   * POST is delayed behind A's newer POST, and A's borrowed terminal paints
   * its real marker cleanly.
   *
   * Steps:
   * 1. Navigate to `hostA` (which borrows `isoA/tty`) and verify its real
   *    borrowed terminal marker `E2E_ISO_A_MARKER` is rendered.
   * 2. Intercept `POST /api/windows/:id/select` for `hostB` with a deterministic
   *    release gate so `hostB`'s select stays in flight until `hostA`'s newer
   *    select finishes, forcing out-of-order server arrival.
   * 3. Click `hostB`, click `hostA`, wait for `hostA`'s select response, then
   *    release `hostB`'s delayed POST and capture its response payload.
   * 4. Assert the delayed `hostB` select was rejected as superseded, tmux
   *    remains on `hostA`, the URL stays on `hostA` without bouncing back to
   *    `hostB`, and `isoA`'s terminal still renders `E2E_ISO_A_MARKER`.
   */
  test("home + borrowed tiles resist delayed out-of-order select on rapid A -> B -> A", async ({ page }) => {
    const sidebar = await gotoServerReady(page, TMUX_SERVER, ISO_HOST_SESS);
    const expand = sidebar.getByRole("button", { name: `Expand ${ISO_HOST_SESS}`, exact: true });
    if (await expand.isVisible().catch(() => false)) {
      await expand.click();
    }

    await page.goto(`/${TMUX_SERVER}/${hostA.slice(1)}`);
    await expect(page).toHaveURL(urlFor(hostA), { timeout: READY_TIMEOUT });
    await waitForTerminalMarker(page, isoA, "E2E_ISO_A_MARKER");
    await expect.poll(() => tmuxActiveWindow(ISO_HOST_SESS), { timeout: READY_TIMEOUT }).toBe(hostA);

    const delayedB: { result: { ok?: boolean; superseded?: boolean } | null } = { result: null };
    let markBIntercepted!: () => void;
    const bIntercepted = new Promise<void>((r) => { markBIntercepted = r; });
    let releaseB!: () => void;
    const bReleaseGate = new Promise<void>((r) => { releaseB = r; });

    const encodedHostB = encodeURIComponent(hostB);
    const encodedHostA = encodeURIComponent(hostA);
    const routePattern = `**/api/windows/${encodedHostB}/select*`;
    await page.route(routePattern, async (route) => {
      markBIntercepted();
      await bReleaseGate;
      const resp = await route.fetch();
      delayedB.result = (await resp.json().catch(() => null)) as { ok?: boolean; superseded?: boolean } | null;
      await route.fulfill({ response: resp });
    });

    try {
      const rowA = sidebar.locator(`[data-window-id="${hostA}"]`).getByRole("button").first();
      const rowB = sidebar.locator(`[data-window-id="${hostB}"]`).getByRole("button").first();
      await rowB.click();
      await bIntercepted;
      await expect(page).toHaveURL(urlFor(hostB), { timeout: READY_TIMEOUT });

      const hostASelectDone = page.waitForResponse(
        (res) => res.url().includes(`/api/windows/${encodedHostA}/select`) && res.status() === 200,
        { timeout: READY_TIMEOUT },
      );
      await rowA.click();
      await hostASelectDone;
      await expect(page).toHaveURL(urlFor(hostA), { timeout: READY_TIMEOUT });

      // Now release B's delayed POST so it arrives strictly out of order after A's POST.
      releaseB();
      await expect.poll(() => delayedB.result, { timeout: READY_TIMEOUT }).not.toBeNull();
      expect(delayedB.result?.superseded).toBe(true);

      // URL, tmux active window, and borrowed tile marker must remain on hostA / isoA.
      await page.waitForTimeout(500);
      await expect(page).toHaveURL(urlFor(hostA));
      expect(tmuxActiveWindow(ISO_HOST_SESS)).toBe(hostA);
      await waitForTerminalMarker(page, isoA, "E2E_ISO_A_MARKER");
    } finally {
      releaseB();
      await page.unroute(routePattern);
    }
  });

  /**
   * Proves: Same-session rapid A -> B -> A switching resists a delayed
   * out-of-order select for B, paints A's real marker, and still follows a
   * subsequent genuine external `tmux select-window` to C.
   *
   * Steps:
   * 1. Navigate to `swA` in `sameSess` and confirm `E2E_SW_A_MARKER` paints.
   * 2. Hold `POST /api/windows/<swB>/select` behind a deterministic gate, click
   *    `swB`, click `swA`, wait for `swA`'s select response, then release `swB`.
   * 3. Verify `swB`'s delayed POST is marked superseded, the URL stays on
   *    `swA`, and `E2E_SW_A_MARKER` is rendered in `swA`'s terminal.
   * 4. Run an external `tmux select-window` to `swC` and assert the UI follows
   *    `swC` and renders `E2E_SW_C_MARKER`.
   */
  test("same-session rapid A -> B -> A resists stale rollback while following genuine external changes", async ({ page }) => {
    const sidebar = await gotoServerReady(page, TMUX_SERVER, SAME_SESS);
    const expand = sidebar.getByRole("button", { name: `Expand ${SAME_SESS}`, exact: true });
    if (await expand.isVisible().catch(() => false)) {
      await expand.click();
    }

    await page.goto(`/${TMUX_SERVER}/${swA.slice(1)}`);
    await expect(page).toHaveURL(urlFor(swA), { timeout: READY_TIMEOUT });
    await waitForTerminalMarker(page, swA, "E2E_SW_A_MARKER");
    await expect.poll(() => tmuxActiveWindow(SAME_SESS), { timeout: READY_TIMEOUT }).toBe(swA);

    const delayedB: { result: { ok?: boolean; superseded?: boolean } | null } = { result: null };
    let markBIntercepted!: () => void;
    const bIntercepted = new Promise<void>((r) => { markBIntercepted = r; });
    let releaseB!: () => void;
    const bReleaseGate = new Promise<void>((r) => { releaseB = r; });

    const encodedSwB = encodeURIComponent(swB);
    const encodedSwA = encodeURIComponent(swA);
    const routePattern = `**/api/windows/${encodedSwB}/select*`;
    await page.route(routePattern, async (route) => {
      markBIntercepted();
      await bReleaseGate;
      const resp = await route.fetch();
      delayedB.result = (await resp.json().catch(() => null)) as { ok?: boolean; superseded?: boolean } | null;
      await route.fulfill({ response: resp });
    });

    try {
      const rowA = sidebar.locator(`[data-window-id="${swA}"]`).getByRole("button").first();
      const rowB = sidebar.locator(`[data-window-id="${swB}"]`).getByRole("button").first();
      await rowB.click();
      await bIntercepted;
      await expect(page).toHaveURL(urlFor(swB), { timeout: READY_TIMEOUT });

      const swASelectDone = page.waitForResponse(
        (res) => res.url().includes(`/api/windows/${encodedSwA}/select`) && res.status() === 200,
        { timeout: READY_TIMEOUT },
      );
      await rowA.click();
      await swASelectDone;
      await expect(page).toHaveURL(urlFor(swA), { timeout: READY_TIMEOUT });

      releaseB();
      await expect.poll(() => delayedB.result, { timeout: READY_TIMEOUT }).not.toBeNull();
      expect(delayedB.result?.superseded).toBe(true);

      await page.waitForTimeout(500);
      await expect(page).toHaveURL(urlFor(swA));
      expect(tmuxActiveWindow(SAME_SESS)).toBe(swA);
      await waitForTerminalMarker(page, swA, "E2E_SW_A_MARKER");
    } finally {
      releaseB();
      await page.unroute(routePattern);
    }

    // Genuine external tmux change must still move the UI to swC.
    selectWindowExternally(swC);
    await expect(page).toHaveURL(urlFor(swC), { timeout: READY_TIMEOUT });
    await waitForTerminalMarker(page, swC, "E2E_SW_C_MARKER");
  });

  /**
   * Proves: Cross-session rapid A -> B -> A switching resists a delayed
   * out-of-order select reply, renders fresh target content without stale
   * buffer bleed, routes keystrokes exclusively to the intended target pane,
   * and preserves fresh content across browser Back/Forward traversal.
   *
   * Steps:
   * 1. Navigate to `crossA` in `CROSS_A_SESS` and verify `E2E_CROSS_A_MARKER`
   *    renders in its terminal buffer.
   * 2. Hold `POST /api/windows/<crossB>/select` behind a deterministic gate,
   *    click `crossB`, click `crossA`, wait for `crossA`'s select response,
   *    and release `crossB`'s delayed POST.
   * 3. Assert the URL stays on `crossA`, `crossA`'s buffer shows
   *    `E2E_CROSS_A_MARKER` (never `E2E_CROSS_B_MARKER`), and typing
   *    `KEY_ONLY_A` into the terminal lands only in `crossA`'s tmux pane.
   * 4. Switch cross-session to `crossB`, verify `E2E_CROSS_B_MARKER` is fresh
   *    and `E2E_CROSS_A_MARKER` is absent, and type `KEY_ONLY_B` into the
   *    terminal verifying it lands exclusively in `crossB`'s tmux pane.
   * 5. Exercise browser Back (`page.goBack`) to `crossA` and Forward
   *    (`page.goForward`) to `crossB`, confirming each destination displays
   *    its own fresh marker.
   */
  test("cross-session rapid A -> B -> A, Back/Forward, and keystroke routing target only the intended pane", async ({ page }) => {
    const sidebar = await gotoServerReady(page, TMUX_SERVER, CROSS_A_SESS);
    for (const sess of [CROSS_A_SESS, CROSS_B_SESS]) {
      const expand = sidebar.getByRole("button", { name: `Expand ${sess}`, exact: true });
      if (await expand.isVisible().catch(() => false)) {
        await expand.click();
      }
    }

    await page.goto(`/${TMUX_SERVER}/${crossA.slice(1)}`);
    await expect(page).toHaveURL(urlFor(crossA), { timeout: READY_TIMEOUT });
    await waitForTerminalMarker(page, crossA, "E2E_CROSS_A_MARKER");

    const delayedB: { result: { ok?: boolean; superseded?: boolean } | null } = { result: null };
    let markBIntercepted!: () => void;
    const bIntercepted = new Promise<void>((r) => { markBIntercepted = r; });
    let releaseB!: () => void;
    const bReleaseGate = new Promise<void>((r) => { releaseB = r; });

    const encodedCrossB = encodeURIComponent(crossB);
    const encodedCrossA = encodeURIComponent(crossA);
    const routePattern = `**/api/windows/${encodedCrossB}/select*`;
    await page.route(routePattern, async (route) => {
      markBIntercepted();
      await bReleaseGate;
      const resp = await route.fetch();
      delayedB.result = (await resp.json().catch(() => null)) as { ok?: boolean; superseded?: boolean } | null;
      await route.fulfill({ response: resp });
    });

    const rowA = sidebar.locator(`[data-window-id="${crossA}"]`).getByRole("button").first();
    const rowB = sidebar.locator(`[data-window-id="${crossB}"]`).getByRole("button").first();

    try {
      await rowB.click();
      await bIntercepted;
      const crossASelectDone = page.waitForResponse(
        (res) => res.url().includes(`/api/windows/${encodedCrossA}/select`) && res.status() === 200,
        { timeout: READY_TIMEOUT },
      );
      await rowA.click();
      await crossASelectDone;
      await expect(page).toHaveURL(urlFor(crossA), { timeout: READY_TIMEOUT });

      releaseB();
      await expect.poll(() => delayedB.result, { timeout: READY_TIMEOUT }).not.toBeNull();
      await page.waitForTimeout(300);
      await expect(page).toHaveURL(urlFor(crossA));
      await waitForTerminalMarker(page, crossA, "E2E_CROSS_A_MARKER");
      expect(await terminalBufferContains(page, crossA, "E2E_CROSS_B_MARKER")).toBe(false);
    } finally {
      releaseB();
      await page.unroute(routePattern);
    }

    // Send a keystroke burst into crossA and verify it reaches ONLY crossA.
    await page.evaluate((wid) => window.__rkTerminals?.[wid]?.focus(), crossA);
    await page.keyboard.type("KEY_ONLY_A\r");
    await expect.poll(() => capturePaneText(crossA), { timeout: READY_TIMEOUT }).toContain("KEY_ONLY_A");
    expect(capturePaneText(crossB)).not.toContain("KEY_ONLY_A");

    // Clean cross-session switch to crossB: verify fresh marker (no stale A)
    // and keystrokes land exclusively in crossB.
    await rowB.click();
    await expect(page).toHaveURL(urlFor(crossB), { timeout: READY_TIMEOUT });
    await waitForTerminalMarker(page, crossB, "E2E_CROSS_B_MARKER");
    expect(await terminalBufferContains(page, crossB, "E2E_CROSS_A_MARKER")).toBe(false);

    await page.evaluate((wid) => window.__rkTerminals?.[wid]?.focus(), crossB);
    await page.keyboard.type("KEY_ONLY_B\r");
    await expect.poll(() => capturePaneText(crossB), { timeout: READY_TIMEOUT }).toContain("KEY_ONLY_B");
    expect(capturePaneText(crossA)).not.toContain("KEY_ONLY_B");

    // Browser Back returns to crossA with fresh content; Forward returns to crossB.
    await page.goBack();
    await expect(page).toHaveURL(urlFor(crossA), { timeout: READY_TIMEOUT });
    await waitForTerminalMarker(page, crossA, "E2E_CROSS_A_MARKER");
    expect(await terminalBufferContains(page, crossA, "E2E_CROSS_B_MARKER")).toBe(false);

    await page.goForward();
    await expect(page).toHaveURL(urlFor(crossB), { timeout: READY_TIMEOUT });
    await waitForTerminalMarker(page, crossB, "E2E_CROSS_B_MARKER");
    expect(await terminalBufferContains(page, crossB, "E2E_CROSS_A_MARKER")).toBe(false);
  });

  /**
   * Proves: Closing the viewed window externally and recovering from a
   * transient network disconnect/reconnect both preserve fresh terminal
   * content and accurate keystroke delivery on the surviving window.
   *
   * Steps:
   * 1. Navigate to `crossTemp` in `CROSS_B_SESS` and verify
   *    `E2E_CROSS_TEMP_MARKER` paints.
   * 2. Kill `crossTemp` externally via `tmux kill-window` and assert the UI
   *    redirects cleanly to surviving sibling `crossB` with
   *    `E2E_CROSS_B_MARKER` rendered.
   * 3. Toggle browser offline/online (`context.setOffline`) to force a
   *    WebSocket drop and reconnect, then verify `crossB` stays live and
   *    accepts `KEY_AFTER_RECONNECT` exclusively into `crossB`'s tmux pane.
   */
  test("external window close and socket reconnect recover cleanly with accurate keystroke routing", async ({ page, context }) => {
    await gotoServerReady(page, TMUX_SERVER, CROSS_B_SESS);
    await page.goto(`/${TMUX_SERVER}/${crossTemp.slice(1)}`);
    await expect(page).toHaveURL(urlFor(crossTemp), { timeout: READY_TIMEOUT });
    await waitForTerminalMarker(page, crossTemp, "E2E_CROSS_TEMP_MARKER");

    // Kill crossTemp externally -> must redirect cleanly to surviving sibling crossB.
    killWindowExternally(crossTemp);
    await expect(page).toHaveURL(urlFor(crossB), { timeout: READY_TIMEOUT });
    await waitForTerminalMarker(page, crossB, "E2E_CROSS_B_MARKER");

    // Force a transient network drop & reconnect, then verify live input routing.
    await context.setOffline(true);
    await page.waitForTimeout(300);
    await context.setOffline(false);

    await expect(page).toHaveURL(urlFor(crossB), { timeout: READY_TIMEOUT });
    await waitForTerminalMarker(page, crossB, "E2E_CROSS_B_MARKER");
    await page.evaluate((wid) => window.__rkTerminals?.[wid]?.focus(), crossB);
    await page.keyboard.type("KEY_AFTER_RECONNECT\r");
    await expect.poll(() => capturePaneText(crossB), { timeout: READY_TIMEOUT }).toContain("KEY_AFTER_RECONNECT");
    expect(capturePaneText(crossA)).not.toContain("KEY_AFTER_RECONNECT");
  });
});
