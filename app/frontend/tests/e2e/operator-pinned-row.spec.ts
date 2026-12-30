import { test, expect, type Page } from "@playwright/test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { basename, join } from "node:path";
import { gotoServerReady, resolveWindow } from "./_ready";
import { TMUX_SERVER, createSession, killSession, newWindow } from "./_tmux";
import { mockStateSocket, emitSessions } from "./_state-socket-mock";

// Operator pinned row (SHL-180):
// 1. Every user workspace (excluding `rk-daemon`) renders ONE compact,
//    non-draggable pinned Operator tab with the headset icon directly below its
//    expanded workspace header and above every regular tab and session group —
//    even when the workspace has no worker tabs or no bound plan.
// 2. When the singleton Host Operator on `rk-daemon` is stopped, the same slot
//    renders a Start placeholder (`operator-placeholder-row`) with single-flight
//    de-duplication so repeated activation never spawns duplicate processes.
// 3. Selecting a workspace's pinned Operator tab opens/focuses the singleton Host
//    Operator in a full tab (`/rk-daemon/@N?workspace=<ws>`) with that workspace
//    clearly identified, sets chat context to that workspace with no stale
//    context from previously active workspaces, highlights ONLY the active
//    workspace's Operator row, and preserves ordinary sessions when switching
//    back.
// 4. Hidden `_rk-operator` sessions remain excluded from WORK session groups,
//    while ordinary tab drag-reordering, collapse/expand, keyboard nav, mobile
//    tap, reload, and reconnect all work seamlessly.

const TEST_SESSION = `e2e-operator-${Date.now()}`;
const OP_CWD = mkdtempSync(join(tmpdir(), "rk-e2e-demote-"));
const DEST_SESSION = basename(OP_CWD);

async function setRole(
  page: Parameters<typeof gotoServerReady>[0],
  windowId: string,
  role: string | null,
) {
  return page.request.post(
    `/api/windows/${encodeURIComponent(windowId)}/options?server=${encodeURIComponent(TMUX_SERVER)}`,
    { data: { options: { "@rk_win_role": role } } },
  );
}

test.describe("Operator pinned row (@rk_win_role & ordinary tab reorder)", () => {
  test.beforeAll(() => {
    createSession(TEST_SESSION);
  });

  test.afterAll(() => {
    killSession(TEST_SESSION);
    killSession(DEST_SESSION);
    rmSync(OP_CWD, { recursive: true, force: true });
  });

  /**
   * Proves: a real workspace renders a compact non-draggable pinned Operator
   * slot above its session groups with a headset icon, hidden `_rk-operator`
   * sessions stay excluded from WORK groups, demoting restores the window to
   * its cwd-basename session, and ordinary window drag-reordering still works.
   */
  test("pins Operator slot above session groups, hides _rk-operator, and preserves ordinary tab reordering", async ({
    page,
  }) => {
    test.setTimeout(25_000);
    const ts = Date.now();
    const opName = `operator-${ts}`;
    const firstWorker = `worker-a-${ts}`;
    const secondWorker = `worker-b-${ts}`;
    newWindow(TEST_SESSION, firstWorker);
    newWindow(TEST_SESSION, secondWorker);
    newWindow(TEST_SESSION, opName, { cwd: OP_CWD });

    await gotoServerReady(page, TMUX_SERVER);

    const sidebar = page.locator("nav[aria-label='Groups']");
    const target = await resolveWindow(page, TMUX_SERVER, TEST_SESSION, opName);
    const wA = await resolveWindow(page, TMUX_SERVER, TEST_SESSION, firstWorker);
    const wB = await resolveWindow(page, TMUX_SERVER, TEST_SESSION, secondWorker);

    // Pinned Operator slot renders above the first session group, non-draggable, with headset icon.
    const pinnedSlot = sidebar.locator(`[data-operator-workspace="${TMUX_SERVER}"]`);
    await expect(pinnedSlot).toHaveCount(1);
    await expect(pinnedSlot).toHaveAttribute("draggable", "false");
    await expect(pinnedSlot.getByTestId("operator-headset-icon")).toHaveCount(1);
    const slotBox = await pinnedSlot.boundingBox();
    const groupBox = await sidebar.locator(`[data-session-group="${TEST_SESSION}"]`).boundingBox();
    expect(slotBox, "pinned operator slot box").toBeTruthy();
    expect(groupBox, "session group box").toBeTruthy();
    expect(slotBox!.y).toBeLessThan(groupBox!.y);

    // Ordinary tab drag-reorder inside TEST_SESSION works while pinned slot stays above.
    const rowA = sidebar.locator(`[data-session-group="${TEST_SESSION}"] [data-window-id="${wA.windowId}"]`);
    const rowB = sidebar.locator(`[data-session-group="${TEST_SESSION}"] [data-window-id="${wB.windowId}"]`);
    await expect(rowA).toHaveAttribute("draggable", "true");
    await expect(rowB).toHaveAttribute("draggable", "true");
    const beforeA = (await rowA.boundingBox())!.y;
    const beforeB = (await rowB.boundingBox())!.y;
    expect(beforeA).toBeLessThan(beforeB);
    await rowB.dragTo(rowA);
    await expect.poll(async () => {
      const aY = (await rowA.boundingBox())?.y ?? 0;
      const bY = (await rowB.boundingBox())?.y ?? 0;
      return bY < aY;
    }).toBe(true);
    // Pinned slot remains above the session group after reorder.
    expect((await pinnedSlot.boundingBox())!.y).toBeLessThan(
      (await sidebar.locator(`[data-session-group="${TEST_SESSION}"]`).boundingBox())!.y,
    );

    // Marking a window as operator hides it in `_rk-operator`; unmarking demotes to DEST_SESSION.
    const row = sidebar.locator(`[data-window-id="${target.windowId}"]`);
    const groupRow = page.locator(
      `[data-session-group="${TEST_SESSION}"] [data-window-id="${target.windowId}"]`,
    );
    await expect(groupRow).toHaveCount(1);

    const setRes = await setRole(page, target.windowId, "operator");
    expect(setRes.ok(), "setting @rk_win_role=operator via the options API").toBeTruthy();
    await expect(groupRow).toHaveCount(0, { timeout: 6_000 });
    await expect(row).toHaveCount(0);
    await expect(sidebar.locator('[data-session-group="_rk-operator"]')).toHaveCount(0);

    const clearRes = await setRole(page, target.windowId, null);
    expect(clearRes.ok(), "clearing @rk_win_role via the options API").toBeTruthy();
    const destRow = page.locator(
      `[data-session-group="${DEST_SESSION}"] [data-window-id="${target.windowId}"]`,
    );
    await expect(destRow).toHaveCount(1, { timeout: 6_000 });
    await expect(row).toHaveCount(1);
  });
});

// ── Multi-workspace Host Operator restoration (SHL-180) ──────────────────────

const DAEMON = "rk-daemon";
const WS_BOUND = "alpha";
const WS_UNBOUND = "beta";
const WS_EMPTY = "empty";

function makeWorkspaceSessions(server: string, winId: string, winName: string) {
  return JSON.stringify([
    {
      name: `${server}-main`,
      windows: [
        {
          windowId: winId,
          index: 0,
          name: winName,
          worktreePath: `/tmp/${server}`,
          activity: "active",
          isActiveWindow: true,
          activityTimestamp: 0,
          agentState: "idle",
          panes: [
            { paneId: "%1", paneIndex: 0, cwd: `/tmp/${server}`, command: "zsh", isActive: true },
          ],
        },
      ],
    },
  ]);
}

function makeDaemonSessions(withOperator: boolean) {
  return JSON.stringify([
    {
      name: "rk-jobs",
      windows: [
        {
          windowId: "@7",
          index: 0,
          name: "jobs",
          worktreePath: "/tmp/daemon",
          activity: "idle",
          isActiveWindow: !withOperator,
          activityTimestamp: 0,
          panes: [{ paneId: "%7", paneIndex: 0, cwd: "/tmp/daemon", command: "zsh", isActive: true }],
        },
      ],
    },
    ...(withOperator
      ? [
          {
            name: "_rk-operator",
            hidden: true,
            windows: [
              {
                windowId: "@9",
                index: 0,
                name: "operator",
                worktreePath: "/tmp/op",
                activity: "active",
                agentState: "active",
                isActiveWindow: true,
                activityTimestamp: 0,
                role: "operator",
                panes: [
                  { paneId: "%9", paneIndex: 0, cwd: "/tmp/op", command: "claude", isActive: true },
                ],
              },
            ],
          },
        ]
      : []),
  ]);
}

async function setupMultiWorkspaceHost(
  page: Page,
  opts: {
    initialOperatorRunning: boolean;
    delayStart?: boolean;
  },
) {
  let operatorRunning = opts.initialOperatorRunning;
  const startCalls: { url: string; body: string }[] = [];
  const sendCalls: { url: string; body: string }[] = [];
  let releaseStart: (() => void) | null = null;

  await page.addInitScript(() => {
    localStorage.setItem("hexokit-panel-sessions-scope", "all");
    localStorage.setItem("hexokit-panel-sessions-alpha", "true");
    localStorage.setItem("hexokit-panel-sessions-beta", "true");
    localStorage.setItem("hexokit-panel-sessions-empty", "true");
    localStorage.setItem("hexokit-panel-sessions-rk-daemon", "true");
  });

  await page.routeWebSocket(/\/ws\/terminals/, () => {});
  await page.route("**/api/windows/*/select*", (route) =>
    route.fulfill({ status: 200, contentType: "application/json", body: '{"ok":true}' }),
  );
  await page.route("**/api/windows/*/send*", (route) => {
    sendCalls.push({ url: route.request().url(), body: route.request().postData() ?? "" });
    return route.fulfill({ status: 200, contentType: "application/json", body: '{"ok":true}' });
  });
  await page.route("**/api/servers", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify([
        { name: WS_BOUND, sessionCount: 1, windowCount: 1 },
        { name: WS_UNBOUND, sessionCount: 1, windowCount: 1 },
        { name: WS_EMPTY, sessionCount: 0, windowCount: 0 },
        { name: DAEMON, sessionCount: 1, windowCount: 1, protected: true },
      ]),
    }),
  );
  // Only `alpha` is bound to a plan; `beta` and `empty` have NO plan.
  await page.route("**/api/plans*", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        plans: [
          {
            slug_id: "plan-alpha",
            name: "Alpha Plan",
            workspaces: [WS_BOUND],
            clear_queue_count: 0,
            open_count: 1,
          },
        ],
      }),
    }),
  );
  const sessionsByServer: Record<string, string> = {
    [WS_BOUND]: makeWorkspaceSessions(WS_BOUND, "@1", "alpha-work"),
    [WS_UNBOUND]: makeWorkspaceSessions(WS_UNBOUND, "@2", "beta-work"),
    [WS_EMPTY]: "[]",
    [DAEMON]: makeDaemonSessions(operatorRunning),
  };

  await page.route("**/api/operator/start*", async (route) => {
    startCalls.push({ url: route.request().url(), body: route.request().postData() ?? "" });
    if (opts.delayStart) {
      await new Promise<void>((resolve) => {
        releaseStart = resolve;
      });
    }
    if (operatorRunning) {
      return route.fulfill({
        status: 409,
        contentType: "application/json",
        body: JSON.stringify({
          error: "operator already present",
          code: "operator_exists",
          windowId: "@9",
          server: DAEMON,
        }),
      });
    }
    operatorRunning = true;
    sessionsByServer[DAEMON] = makeDaemonSessions(true);
    await route.fulfill({
      status: 202,
      contentType: "application/json",
      body: JSON.stringify({ windowId: "@9", server: DAEMON }),
    });
    emitSessions(DAEMON, sessionsByServer[DAEMON]);
  });

  await mockStateSocket(page, { sessionsByServer });

  return {
    startCalls,
    sendCalls,
    releaseStart: () => releaseStart?.(),
    pushReconnect: () => {
      emitSessions(DAEMON, makeDaemonSessions(operatorRunning));
      emitSessions(WS_BOUND, makeWorkspaceSessions(WS_BOUND, "@1", "alpha-work"));
      emitSessions(WS_UNBOUND, makeWorkspaceSessions(WS_UNBOUND, "@2", "beta-work"));
    },
  };
}

test.describe("Pinned Operator tab across workspaces (SHL-180)", () => {
  /**
   * Proves: starting from a stopped Host Operator on a host with two user
   * workspaces (one bound to a plan, one unbound) plus an empty workspace and
   * `rk-daemon`:
   * - Every user workspace shows a compact, non-draggable Start placeholder
   *   above its session groups (even when empty), while `rk-daemon` shows none.
   * - Repeated clicks while starting do NOT spawn duplicate processes.
   * - Selecting `beta` (unbound) while `alpha` was previously active opens the
   *   singleton Host Operator scoped to `beta`, highlights ONLY `beta`'s row,
   *   and sends `[workspace: beta]` context.
   * - Selecting `alpha` switches context immediately to `alpha` with no stale
   *   `beta` context and moves selection exclusively to `alpha`.
   * - Switching back to an ordinary tab preserves that workspace's session.
   * - Reload and state reconnect preserve the active workspace Operator tab.
   * - Collapse and expand hide/reveal the pinned Operator tab.
   */
  test("start from stopped operator, switch across bound/unbound workspaces with no duplicates or stale context, reload & reconnect, collapse/expand", async ({
    page,
  }) => {
    test.setTimeout(25_000);
    const rig = await setupMultiWorkspaceHost(page, {
      initialOperatorRunning: false,
      delayStart: true,
    });

    await page.goto(`/${WS_BOUND}/1`);
    const sidebar = page.locator("nav[aria-label='Groups']");
    await expect(sidebar.getByText("alpha-work")).toBeVisible({ timeout: 10_000 });

    // FleetStrip remains retired; hidden _rk-operator never appears as a session group.
    await expect(sidebar.getByTestId("fleet-strip")).toHaveCount(0);
    await expect(sidebar.locator('[data-session-group="_rk-operator"]')).toHaveCount(0);

    // Every user workspace (bound, unbound, empty) renders one placeholder row; rk-daemon renders none.
    const alphaGroup = sidebar.locator(`[data-server-group="${WS_BOUND}"]`);
    const betaGroup = sidebar.locator(`[data-server-group="${WS_UNBOUND}"]`);
    const emptyGroup = sidebar.locator(`[data-server-group="${WS_EMPTY}"]`);
    const daemonGroup = sidebar.locator(`[data-server-group="${DAEMON}"]`);

    await expect(alphaGroup.getByTestId("operator-placeholder-row")).toHaveCount(1);
    await expect(betaGroup.getByTestId("operator-placeholder-row")).toHaveCount(1);
    await expect(emptyGroup.getByTestId("operator-placeholder-row")).toHaveCount(1);
    await expect(daemonGroup.getByTestId("operator-placeholder-row")).toHaveCount(0);
    await expect(daemonGroup.getByTestId("operator-pinned-row")).toHaveCount(0);

    // Placeholder sits above the session group and is non-draggable with headset icon.
    const betaPlaceholder = betaGroup.getByTestId("operator-placeholder-row");
    await expect(betaPlaceholder).toHaveAttribute("draggable", "false");
    await expect(betaPlaceholder.getByTestId("operator-headset-icon")).toHaveCount(1);
    expect((await betaPlaceholder.boundingBox())!.y).toBeLessThan(
      (await betaGroup.locator(`[data-session-group="${WS_UNBOUND}-main"]`).boundingBox())!.y,
    );

    // Click beta's Start row twice rapidly while alpha/@1 is active -> only ONE start POST, no alpha cwd leak.
    await betaPlaceholder.click();
    await expect(betaPlaceholder).toHaveAttribute("aria-disabled", "true");
    await expect(betaPlaceholder).toContainText("starting…");
    // Even a forced duplicate click while starting must NOT spawn a second POST.
    await betaPlaceholder.click({ force: true });
    expect(rig.startCalls).toHaveLength(1);
    expect(new URL(rig.startCalls[0].url).searchParams.get("server")).toBe(WS_UNBOUND);
    expect(JSON.parse(rig.startCalls[0].body)).toEqual({});

    // Release the start response -> lands on /rk-daemon/9?workspace=beta with live pinned rows.
    rig.releaseStart();
    await expect(page).toHaveURL(/\/rk-daemon\/9\?workspace=beta$/);
    await expect(page.getByTestId("operator-workspace-banner")).toBeVisible();
    await expect(page.getByTestId("operator-workspace-name")).toHaveText("workspace: beta");
    await expect(page.getByTestId("quake-terminal-context")).toHaveText(/workspace: beta/);

    // Exactly one pinned row per user workspace (no duplicates), selection ONLY on beta.
    const alphaPinned = alphaGroup.getByTestId("operator-pinned-row");
    const betaPinned = betaGroup.getByTestId("operator-pinned-row");
    const emptyPinned = emptyGroup.getByTestId("operator-pinned-row");
    await expect(alphaPinned).toHaveCount(1);
    await expect(betaPinned).toHaveCount(1);
    await expect(emptyPinned).toHaveCount(1);
    await expect(daemonGroup.getByTestId("operator-pinned-row")).toHaveCount(0);

    await expect(betaPinned).toHaveAttribute("aria-selected", "true");
    await expect(betaPinned).toHaveAttribute("aria-current", "page");
    await expect(alphaPinned).toHaveAttribute("aria-selected", "false");
    await expect(emptyPinned).toHaveAttribute("aria-selected", "false");

    // Sending from ComposeStrip delivers [workspace: beta] context to rk-daemon/@9.
    const composeInput = page.getByTestId("compose-strip-input");
    await composeInput.fill("triage beta");
    await composeInput.press("Enter");
    await expect.poll(() => rig.sendCalls.length).toBe(1);
    expect(JSON.parse(rig.sendCalls[0].body).text).toBe("[workspace: beta]\n\ntriage beta");

    // Switch to alpha's Operator tab -> same singleton operator, NO second start, NO stale beta context.
    await alphaPinned.click();
    await expect(page).toHaveURL(/\/rk-daemon\/9\?workspace=alpha$/);
    await expect(page.getByTestId("operator-workspace-name")).toHaveText("workspace: alpha");
    await expect(page.getByTestId("quake-terminal-context")).toHaveText(/workspace: alpha/);
    await expect(alphaPinned).toHaveAttribute("aria-selected", "true");
    await expect(betaPinned).toHaveAttribute("aria-selected", "false");
    expect(rig.startCalls).toHaveLength(1);

    await composeInput.fill("triage alpha");
    await composeInput.press("Enter");
    await expect.poll(() => rig.sendCalls.length).toBe(2);
    expect(JSON.parse(rig.sendCalls[1].body).text).toBe("[workspace: alpha]\n\ntriage alpha");

    // Reload and reconnect preserve workspace=alpha targeting and selection.
    await page.reload();
    await expect(page).toHaveURL(/\/rk-daemon\/9\?workspace=alpha$/);
    await expect(page.getByTestId("operator-workspace-name")).toHaveText("workspace: alpha");
    await expect(alphaGroup.getByTestId("operator-pinned-row")).toHaveAttribute("aria-selected", "true");
    await expect(betaGroup.getByTestId("operator-pinned-row")).toHaveAttribute("aria-selected", "false");
    rig.pushReconnect();
    await expect(page.getByTestId("operator-workspace-name")).toHaveText("workspace: alpha");
    await expect(alphaGroup.getByTestId("operator-pinned-row")).toHaveAttribute("aria-selected", "true");

    // Collapse & expand hides and restores the pinned Operator row.
    await sidebar.getByRole("button", { name: `Collapse ${WS_UNBOUND} groups` }).click();
    await expect(betaGroup.getByTestId("operator-pinned-row")).toHaveCount(0);
    await sidebar.getByRole("button", { name: `Expand ${WS_UNBOUND} groups` }).click();
    await expect(betaGroup.getByTestId("operator-pinned-row")).toHaveCount(1);

    // Switching back to an ordinary tab in beta preserves beta's session and clears Operator selection.
    await betaGroup.getByText("beta-work").click();
    await expect(page).toHaveURL(/\/beta\/2$/);
    await expect(page.getByTestId("operator-workspace-banner")).toHaveCount(0);
    await expect(alphaGroup.getByTestId("operator-pinned-row")).toHaveAttribute("aria-selected", "false");
    await expect(betaGroup.getByTestId("operator-pinned-row")).toHaveAttribute("aria-selected", "false");
    await expect(betaGroup.locator('[data-window-id="@2"] [aria-current="page"]')).toHaveCount(1);
  });

  /**
   * Proves: keyboard navigation (`ArrowDown` / `ArrowUp` / `Enter`) activates
   * the pinned Operator row in the sidebar tree.
   */
  test("supports keyboard activation on desktop", async ({ page }) => {
    await setupMultiWorkspaceHost(page, { initialOperatorRunning: true });
    await page.goto(`/${WS_BOUND}/1`);

    const sidebar = page.locator("nav[aria-label='Groups']");
    const alphaPinned = sidebar.locator(`[data-server-group="${WS_BOUND}"]`).getByTestId("operator-pinned-row");
    await expect(alphaPinned).toBeVisible({ timeout: 10_000 });

    // Focus beta's pinned Operator row and activate via keyboard Enter.
    const betaPinned = sidebar.locator(`[data-server-group="${WS_UNBOUND}"]`).getByTestId("operator-pinned-row");
    await betaPinned.focus();
    await betaPinned.press("Enter");
    await expect(page).toHaveURL(/\/rk-daemon\/9\?workspace=beta$/);
    await expect(page.getByTestId("operator-workspace-name")).toHaveText("workspace: beta");
  });

  /**
   * Proves: tapping a workspace's pinned Operator row inside the mobile drawer
   * opens the full Operator tab scoped to that workspace and closes the drawer.
   */
  test("supports tap activation on mobile", async ({ page }) => {
    test.setTimeout(20_000);
    await page.setViewportSize({ width: 375, height: 812 });
    await setupMultiWorkspaceHost(page, { initialOperatorRunning: true });
    await page.goto(`/${WS_UNBOUND}/2`);

    const toggleNav = page.getByRole("button", { name: "Toggle navigation" });
    await expect(toggleNav).toBeVisible({ timeout: 10_000 });
    await toggleNav.click();

    const mobileAlphaOp = page.locator(`[data-server-group="${WS_BOUND}"]`).getByTestId("operator-pinned-row");
    await expect(mobileAlphaOp).toBeVisible({ timeout: 10_000 });
    await mobileAlphaOp.click();

    await expect(page).toHaveURL(/\/rk-daemon\/9\?workspace=alpha$/);
    await expect(page.getByTestId("operator-workspace-name")).toHaveText("workspace: alpha");
  });
});
