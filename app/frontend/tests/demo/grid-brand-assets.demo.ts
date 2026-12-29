/**
 * Demo: Channel-aware HexoKit Grid logo mark (C3 Stock-Floor Bright 18-polygon
 * 2×2 chess cube), monochrome `GRID` brand crumb pill badge, `HexoKit Grid`
 * browser title, and Grid SVG asset on desktop (`1280×800`) and mobile
 * (`375×812`) viewports (`just demo grid-brand-assets`).
 *
 * Shared setup:
 * - Intercepts `GET /api/health` to stamp `channel: "grid"` onto the live rig
 *   response so both Before (base `grid` branch without channel-aware UI) and
 *   After (C3 Grid logo + `GRID` badge + `HexoKit Grid` title) run through the
 *   same scenario on the isolated rig.
 */
import { beat, expect, test } from "./_demo";

/**
 * Proves: On `channel=grid`, HexoKit renders the distinct 18-polygon C3 Grid
 * logo mark, monochrome `GRID` brand crumb badge, and `HexoKit Grid` dashboard
 * title on desktop and mobile while preserving hover orbit sweep and clean
 * Grid SVG asset serving.
 *
 * Steps:
 * 1. Route-intercept `GET /api/health` to inject `channel: "grid"` into the
 *    live rig health payload.
 * 2. Load `/` (Host Overview) and dwell to display the top-bar brand mark and
 *    document title (`HexoKit` on Before vs `HexoKit Grid` + C3 mark + `GRID`
 *    badge on After).
 * 3. On desktop, hover the `HexoKit home` brand link to trigger the ring orbit
 *    sweep on the Grid logo; on mobile, navigate to a server view and open the
 *    mobile sidebar drawer to display the `SidebarBrand` Grid logo and badge.
 * 4. On After, verify the 18-polygon C3 mark, `GRID` badge, `HexoKit Grid`
 *    title, and `/icon-grid.svg` asset availability.
 */
test("channel-aware HexoKit Grid logo, brand badge, and title on desktop and mobile", async ({
  page,
  request,
}, testInfo) => {
  const isBefore = process.env.DEMO_VARIANT === "before";
  const isMobile = testInfo.project.name === "mobile";

  await page.route("**/api/health", async (route) => {
    const response = await route.fetch();
    const json = (await response.json()) as Record<string, unknown>;
    await route.fulfill({
      response,
      contentType: "application/json",
      body: JSON.stringify({ ...json, channel: "grid" }),
    });
  });

  await page.goto("/");
  await expect(page.getByRole("button", { name: "More controls" })).toBeVisible();
  await beat(page, 1_000);

  if (isBefore) {
    await expect(page).toHaveTitle(/^HexoKit( — |$)/);
  } else {
    await expect(page).toHaveTitle(/^HexoKit Grid( — |$)/);
  }

  if (!isMobile) {
    const brand = page.getByLabel("HexoKit home");
    await expect(brand).toBeVisible();

    if (isBefore) {
      await expect(brand.getByTestId("grid-brand-badge")).toHaveCount(0);
      await brand.hover();
      await beat(page, 1_200);
      return;
    }

    await expect(brand.getByTestId("grid-brand-badge")).toHaveText("GRID");
    const svg = brand.locator('svg[data-logo-variant="grid"]');
    await expect(svg).toBeVisible();
    await expect(svg.locator("polygon")).toHaveCount(18);

    // Verify canonical Grid SVG asset is served cleanly.
    const gridSvgRes = await request.get("/icon-grid.svg");
    expect(gridSvgRes.ok()).toBe(true);
    const gridSvgText = await gridSvgRes.text();
    expect(gridSvgText).toContain("#b0b0b0");
    expect((gridSvgText.match(/<polygon\b/g) ?? []).length).toBe(18);

    // Trigger hover orbit sweep on the Grid logo border segments.
    await brand.hover();
    await beat(page, 1_400);
    return;
  }

  // Mobile: open a server route from the isolated rig so the mobile sidebar
  // drawer renders SidebarBrand with the Grid logo mark and GRID badge.
  const serversRes = await request.get("/api/servers");
  expect(serversRes.ok()).toBe(true);
  const servers = (await serversRes.json()) as Array<{ name: string }>;
  const targetServer = servers[0]?.name;
  expect(targetServer).toBeTruthy();

  await page.goto(`/${encodeURIComponent(targetServer)}`);
  const navToggle = page.getByRole("button", { name: "Toggle navigation" }).first();
  await expect(navToggle).toBeVisible();
  await navToggle.tap();
  await beat(page, 800);

  const nav = page.getByRole("navigation", { name: "Groups" });
  await expect(nav).toBeVisible();

  if (isBefore) {
    await expect(nav.getByTestId("grid-brand-badge")).toHaveCount(0);
    await beat(page, 1_200);
    return;
  }

  await expect(nav.getByTestId("grid-brand-badge")).toHaveText("GRID");
  const mobileSvg = nav.locator('svg[data-logo-variant="grid"]');
  await expect(mobileSvg).toBeVisible();
  await expect(mobileSvg.locator("polygon")).toHaveCount(18);
  await beat(page, 1_400);
});
