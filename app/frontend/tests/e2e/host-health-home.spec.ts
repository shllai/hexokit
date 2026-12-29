import { test, expect } from "@playwright/test";

/**
 * The Host host-console home: the HOST HEALTH zone on `/` (`HostOverviewPage`)
 * renders live host-global metrics from the server-independent
 * `useHostMetrics()` stream alongside the pure Grid Workspaces grid.
 *
 * Shared setup: none — relies on the isolated e2e dev rig.
 */
test.describe("HOST HEALTH home zone", () => {
  /**
   * Proves: on the home route `/`, the HOST HEALTH zone is present, shows live
   * host metrics once the server-independent metrics tick arrives, and the
   * Grid Workspaces section above it renders `+ New workspace`.
   *
   * Steps:
   * 1. Navigate to `/`.
   * 2. Assert the `Host health` region (labelled section) is visible.
   * 3. Assert its `Host Health` heading is visible.
   * 4. Wait for the `cpu` and `mem` metric labels to appear.
   * 5. Assert the `+ New workspace` button is visible in the Workspaces zone.
   */
  test("renders live host metrics on / alongside the Grid Workspaces grid", async ({ page }) => {
    await page.goto("/");

    const zone = page.getByRole("region", { name: "Host health" });
    await expect(zone).toBeVisible();
    await expect(zone.getByRole("heading", { name: "Host Health" })).toBeVisible();

    await expect(zone.getByText("cpu")).toBeVisible({ timeout: 10_000 });
    await expect(zone.getByText("mem")).toBeVisible();

    await expect(
      page.getByRole("button", { name: "+ New workspace" }),
    ).toBeVisible();
  });
});
