import { test, expect } from "@playwright/test";

/**
 * Mobile responsive-layout guardrails on pure Grid `/` and `/workspace`:
 * 375×812 viewport must not overflow horizontally, theme switching remains
 * reachable via Settings → Appearance, and the mobile sidebar drawer opens
 * below the TopBar.
 *
 * Shared setup: `beforeEach` sets the viewport to 375×812.
 */
const MOBILE_VIEWPORT = { width: 375, height: 812 };

test.describe("Mobile layout", () => {
  test.beforeEach(async ({ page }) => {
    await page.setViewportSize(MOBILE_VIEWPORT);
  });

  /**
   * Proves: `/` never introduces horizontal overflow at 375px.
   *
   * Steps:
   * 1. Navigate to `/` and wait for the Workspaces heading.
   * 2. Assert `document.body.scrollWidth <= 375`.
   */
  test("page does not overflow horizontally on /", async ({ page }) => {
    await page.goto("/");
    await expect(page.getByRole("region", { name: "Workspaces" })).toBeVisible({ timeout: 10_000 });
    const bodyWidth = await page.evaluate(() => document.body.scrollWidth);
    expect(bodyWidth).toBeLessThanOrEqual(MOBILE_VIEWPORT.width);
  });

  /**
   * Proves: theme switching is reachable via Settings → Appearance on mobile
   * with zero chrome theme buttons in the TopBar or GridSidebar drawer.
   *
   * Steps:
   * 1. Navigate to `/`.
   * 2. Assert no `* theme` button exists in the TopBar; open More controls and
   *    assert no `Theme…` item exists.
   * 3. Open Settings, select `Appearance`, and assert `theme-picker-trigger`
   *    is visible; close with Escape.
   * 4. Open `Toggle navigation` and verify the `Grid navigation` aside
   *    contains zero theme buttons.
   */
  test("theme is reachable via Settings on mobile (no chrome theme button)", async ({
    page,
  }) => {
    await page.goto("/");
    const chevron = page.getByRole("button", { name: "More controls" });
    await expect(chevron).toBeVisible({ timeout: 10_000 });
    await expect(page.getByRole("button", { name: / theme$/ })).toHaveCount(0);
    await chevron.click();
    const menu = page.getByRole("menu", { name: "More controls" });
    await expect(menu).toBeVisible();
    await expect(menu.getByRole("menuitem", { name: /Theme…/ })).toHaveCount(0);

    await page.keyboard.press("Escape");
    const gear = page.getByRole("button", { name: "Open settings" });
    if (await gear.isVisible()) {
      await gear.click();
    } else {
      await chevron.click();
      await menu.getByRole("menuitem", { name: "Settings" }).click();
    }
    const dialog = page.getByRole("dialog", { name: "Settings" });
    await expect(dialog).toBeVisible();
    await dialog.getByRole("tab", { name: "Appearance" }).click();
    await expect(dialog.getByTestId("theme-picker-trigger")).toBeVisible();
    await page.keyboard.press("Escape");

    await page.getByRole("button", { name: "Toggle navigation" }).click();
    await expect(
      page.getByTestId("grid-sidebar").getByRole("button", { name: / theme$/ }),
    ).toHaveCount(0);
  });

  /**
   * Proves: the mobile hamburger opens the `GridSidebar` drawer below the
   * TopBar so the user can always tap `Toggle navigation` again to close it.
   *
   * Steps:
   * 1. Navigate to `/`.
   * 2. Click `Toggle navigation` and assert `grid-sidebar` is visible below `y > 0`.
   * 3. Assert `Toggle navigation` remains visible and clicking it closes the drawer.
   */
  test("mobile drawer opens below top bar", async ({ page }) => {
    await page.goto("/");
    const toggle = page.getByRole("button", { name: "Toggle navigation" });
    await expect(toggle).toBeVisible({ timeout: 10_000 });

    await toggle.click();

    const sidebar = page.getByTestId("grid-sidebar");
    await expect(sidebar).toBeVisible();
    await expect(toggle).toBeVisible();

    const sidebarBox = await sidebar.boundingBox();
    expect(sidebarBox).toBeTruthy();
    expect(sidebarBox!.y).toBeGreaterThan(0);

    await toggle.click();
    await expect(sidebar).not.toBeVisible();
  });
});
