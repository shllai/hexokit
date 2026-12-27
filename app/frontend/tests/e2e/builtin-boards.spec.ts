/**
 * Uses the real daemon, state socket and relay on the isolated Playwright rig.
 * Verifies retirement of FleetStrip, built-in role boards (/board/conductors,
 * /board/operators), and pinned per-workspace operator rows while preserving
 * backend reserved-board pin rejection.
 */
import { expect, test } from "@playwright/test";
import { gotoServerReady, openPalette } from "./_ready";
import { createSession, killSession, listWindows, setWindowOption, TMUX_SERVER } from "./_tmux";

const ROLE_OPTION = "@rk_win_role";
const GROUP = "e2e-retired-role-boards";
const CONDUCTOR = "board-conductor";
const OPERATOR = "board-operator";

test.beforeEach(() => {
  createSession(GROUP, { windows: [CONDUCTOR, OPERATOR] });
});

test.afterEach(() => {
  killSession(GROUP);
});

for (const mobile of [false, true]) {
  /**
   * Proves: FleetStrip and pinned per-workspace operator rows are retired from
   * the sidebar on both desktop and mobile viewports, and navigating directly to
   * /board/conductors or /board/operators renders NotFoundPage while the
   * backend pin guard still rejects reserved role-board names.
   *
   * Steps:
   * 1. Stamp a window with role=operator on the workspace and open the sidebar.
   * 2. Assert FleetStrip, operator-placeholder-row, and operator-note-pulse are absent.
   * 3. Navigate directly to /board/conductors and /board/operators and verify NotFoundPage.
   * 4. Open Cmd+K and verify no Conductors/Operators board-switch entries appear.
   * 5. POST /api/boards/operators/pin and verify 400 reserved-name rejection.
   */
  test(`${mobile ? "mobile" : "desktop"} retires FleetStrip, role board routes, and pinned operator rows`, async ({ page }) => {
    const operatorWin = listWindows(GROUP).find((window) => window.name === OPERATOR)!;
    setWindowOption(operatorWin.windowId, ROLE_OPTION, "operator");

    if (mobile) {
      await page.setViewportSize({ width: 375, height: 812 });
      await page.goto(`/${TMUX_SERVER}`);
      await page.getByRole("button", { name: "Toggle navigation" }).click();
    } else {
      await gotoServerReady(page, TMUX_SERVER, GROUP);
    }

    const sidebar = page.getByRole("navigation", { name: "Groups" });
    await expect(sidebar.getByTestId("fleet-strip")).toHaveCount(0);
    await expect(sidebar.getByTestId("operator-placeholder-row")).toHaveCount(0);
    await expect(sidebar.getByTestId("operator-note-pulse")).toHaveCount(0);
    await expect(sidebar.getByRole("button", { name: "Plans", exact: true })).toBeVisible();
    await expect(sidebar.getByRole("button", { name: "Boards", exact: true })).toBeVisible();
    await expect(sidebar.getByText("Work", { exact: true })).toBeVisible();

    await page.goto("/board/conductors");
    await expect(page.getByText("Page not found")).toBeVisible();

    await page.goto("/board/operators");
    await expect(page.getByText("Page not found")).toBeVisible();

    const palette = await openPalette(page);
    await palette.fill("Board: Switch to");
    await expect(page.getByRole("option", { name: /Conductors|Operators/ })).toHaveCount(0);

    const response = await page.request.post("/api/boards/operators/pin", {
      data: { server: TMUX_SERVER, windowId: operatorWin.windowId },
    });
    expect(response.status()).toBe(400);
    expect(await response.json()).toMatchObject({
      error: expect.stringContaining("built-in board filled by role"),
    });
  });
}
