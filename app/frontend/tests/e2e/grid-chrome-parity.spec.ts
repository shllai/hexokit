import { expect, test, type APIRequestContext } from "@playwright/test";

/**
 * End-to-end verification of `/workspace` top-bar chrome parity, solo-surface
 * header promotion vs. split delegation, single-border framing, shared SVG
 * icons, expandable StatusBar, on-demand diagnostics popover, and Quake
 * Terminal launcher on the live Go `gridstore` API and isolated `hexomuxd` rig.
 *
 * Shared setup:
 * - `beforeEach` and `afterEach` delete all Grid workspaces via
 *   `GET /api/grid/host` and `POST /api/grid/workspaces/{id}/delete`
 *   (`force: true`) so every test runs on a clean store with zero leaked
 *   daemons.
 * - Desktop tests use 1280×800; the mobile test sets 375×812 to verify solo
 *   stack header omission, overflow-free layout, and mobile inline tab rename.
 */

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

async function seedWorkspace(
  request: APIRequestContext,
  slug: string,
  name: string,
): Promise<{ id: string; rev: number; slug: string }> {
  const hostRes = await request.get("/api/grid/host");
  const hostBody = (await hostRes.json()) as { host: { rev: number } };
  const wsRes = await request.post("/api/grid/workspaces", {
    data: {
      expected_rev: hostBody.host.rev,
      slug,
      name,
      default_cwd: "/tmp",
      ephemeral: true,
    },
  });
  expect(wsRes.ok()).toBe(true);
  const wsBody = (await wsRes.json()) as {
    workspace: { id: string; rev: number; slug: string };
  };
  return wsBody.workspace;
}

async function seedTab(
  request: APIRequestContext,
  wsId: string,
  rev: number,
  title: string,
  surface: Record<string, unknown>,
): Promise<{
  rev: number;
  tabId: string;
  stackId: string;
  surfaceId: string;
}> {
  const res = await request.post(`/api/grid/workspaces/${wsId}/tabs`, {
    data: { expected_rev: rev, title, surface },
  });
  expect(res.ok()).toBe(true);
  const body = (await res.json()) as {
    workspace: { rev: number };
    tab: { id: string; focused_stack_id: string; layout: { active_surface_id: string } };
  };
  return {
    rev: body.workspace.rev,
    tabId: body.tab.id,
    stackId: body.tab.focused_stack_id,
    surfaceId: body.tab.layout.active_surface_id,
  };
}

test.describe("Grid Chrome Parity (TopBar, Solo Header Promotion & StatusBar)", () => {
  test.beforeEach(async ({ request }) => {
    await cleanGridWorkspaces(request);
  });

  test.afterEach(async ({ request }) => {
    await cleanGridWorkspaces(request);
  });

  /**
   * Proves: Desktop `/workspace/$workspace/$tab` renders two-row chrome
   * (`32px + 36px`), `+ Tab`, a clean `⋮` overflow menu without tmux-only
   * pane rows, and zero-shift inline tab rename persisted across reload.
   *
   * Steps:
   * 1. Seed a workspace with a solo terminal tab titled `"Build"` and visit it
   *    at `1280×800`.
   * 2. Verify `+ Tab` (`workspace-new-tab`), two-row top bar height (`68px`),
   *    and clean `⋮` menu items (`Operator`, `Settings`, `App zoom`; no
   *    `Split horizontal`, `Close pane`, or `Fixed width`).
   * 3. Click `Rename tab Build`, verify the pinned status dot stays at the exact
   *    same `x` coordinate, edit and press `Escape` to cancel cleanly.
   * 4. Re-enter inline rename, type `"Deploy"`, press `Enter`, reload the page,
   *    and verify `"Deploy"` persisted.
   */
  test("desktop /workspace renders two-row chrome, + Tab, clean overflow menu, and zero-shift inline tab rename", async ({
    page,
    request,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const ws = await seedWorkspace(request, "parity-ws", "Parity WS");
    const t1 = await seedTab(request, ws.id, ws.rev, "Build", {
      kind: "terminal",
      title: "Shell",
      terminal: { cwd: "/tmp" },
    });

    await page.goto(`/workspace/${ws.slug}/${t1.tabId}`);
    await expect(page.getByTestId("workspace-new-tab")).toBeVisible();
    await expect(page.getByTestId("workspace-tab-heading")).toBeVisible();

    const stripBox = await page.getByTestId("browser-host-strip").boundingBox();
    const headerBox = await page.locator("header").first().boundingBox();
    expect(stripBox).toBeTruthy();
    expect(headerBox).toBeTruthy();
    expect(Math.round(stripBox!.height)).toBe(32);
    expect(Math.round(headerBox!.height)).toBe(36);

    // Overflow menu contains App/View items and excludes tmux-only pane rows
    await page.getByRole("button", { name: "More controls" }).click();
    const menu = page.getByRole("menu", { name: "More controls" });
    await expect(menu.getByRole("menuitem", { name: /Operator/ })).toBeVisible();
    await expect(menu.getByRole("menuitem", { name: /Settings/ })).toBeVisible();
    await expect(menu.getByLabel("App zoom")).toBeVisible();
    await expect(menu.getByRole("menuitem", { name: /Split horizontal/ })).toHaveCount(0);
    await expect(menu.getByRole("menuitem", { name: /Close pane/ })).toHaveCount(0);
    await expect(menu.getByRole("menuitemcheckbox", { name: /Fixed width/ })).toHaveCount(0);
    await page.keyboard.press("Escape");

    // Zero-shift inline rename: Escape cancels, Enter persists across reload
    const dotBefore = await page.getByTestId("workspace-tab-status-dot").boundingBox();
    expect(dotBefore).toBeTruthy();

    const heading = page.getByTestId("workspace-tab-heading");
    await heading.getByRole("button", { name: "Rename tab Build" }).click();
    const input = page.getByRole("textbox", { name: "Tab name" });
    await expect(input).toBeFocused();
    const dotDuring = await page.getByTestId("workspace-tab-status-dot").boundingBox();
    expect(Math.abs(dotDuring!.x - dotBefore!.x)).toBeLessThanOrEqual(0.5);

    await input.fill("Cancelled");
    await page.keyboard.press("Escape");
    await expect(heading.getByRole("button", { name: "Rename tab Build" })).toBeVisible();

    await heading.getByRole("button", { name: "Rename tab Build" }).click();
    const input2 = page.getByRole("textbox", { name: "Tab name" });
    await input2.fill("Deploy");
    const renameResp = page.waitForResponse(
      (r) => r.url().includes(`/tabs/${t1.tabId}/update`) && r.request().method() === "POST",
    );
    await page.keyboard.press("Enter");
    await renameResp;

    await page.reload();
    await expect(heading.getByRole("button", { name: "Rename tab Deploy" })).toBeVisible();
  });

  /**
   * Proves: Solo surfaces hide the 30px stack header, use single-border
   * `rk-card-border` framing, and promote surface actions into Row 2; adding a
   * second surface delegates to the 30px stack header with SVG icons and drops
   * Row 2 `paneActions`, and closing back to 1 surface re-promotes solo.
   *
   * Steps:
   * 1. Seed a solo terminal tab and navigate to `/workspace/<slug>/<tab>`.
   * 2. Verify zero stack headers (`0px`), `data-solo="true"`, single outer
   *    `rk-card-border`, and Row 2 `grid-solo-pane-actions` with SVG icons.
   * 3. Add a Webview via `grid-solo-add-surface` -> `grid-solo-add-webview`.
   * 4. Verify `30px` stack header appears with SVG icons and zero Unicode
   *    action glyphs, `grid-solo-pane-actions` disappears, and `GridStack`
   *    carries a single `rounded-md` border without outer `rk-card-border`.
   * 5. Close the Webview via `grid-stack-close-*` and verify solo promotion
   *    returns.
   */
  test("solo surface promotes Row 2 controls with 0px stack header and delegates on split/multi-surface", async ({
    page,
    request,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const ws = await seedWorkspace(request, "parity-solo", "Parity Solo");
    const t1 = await seedTab(request, ws.id, ws.rev, "Solo", {
      kind: "terminal",
      title: "Shell",
      terminal: { cwd: "/tmp" },
    });

    await page.goto(`/workspace/${ws.slug}/${t1.tabId}`);

    // Solo posture
    const stack = page.getByTestId(`grid-stack-${t1.stackId}`);
    await expect(stack).toHaveAttribute("data-solo", "true");
    await expect(page.getByTestId(`grid-stack-header-${t1.stackId}`)).toHaveCount(0);
    await expect(page.getByTestId("grid-workspace-content")).toHaveClass(/rk-card-border/);
    const paneActions = page.getByTestId("grid-solo-pane-actions");
    await expect(paneActions).toBeVisible();
    await expect(paneActions.locator('svg[data-icon="add-surface"]')).toHaveCount(1);
    await expect(paneActions.locator('svg[data-icon="copy-link"]')).toHaveCount(1);
    await expect(paneActions.locator('svg[data-icon="more"]')).toHaveCount(1);
    await expect(paneActions.locator('svg[data-icon="tile-close"]')).toHaveCount(1);

    // Add second surface -> multi-surface stack header (30px) + SVG icons
    await page.getByTestId("grid-solo-add-surface").click();
    await page.getByTestId("grid-solo-add-webview").click();

    const stackHeader = page.getByTestId(`grid-stack-header-${t1.stackId}`);
    await expect(stackHeader).toBeVisible();
    const hdrBox = await stackHeader.boundingBox();
    expect(Math.round(hdrBox!.height)).toBe(30);
    await expect(stack).toHaveAttribute("data-solo", "false");
    await expect(stack).toHaveClass(/rounded-md/);
    await expect(page.getByTestId("grid-workspace-content")).not.toHaveClass(/rk-card-border/);
    await expect(page.getByTestId("grid-solo-pane-actions")).toHaveCount(0);

    await expect(stackHeader.locator('svg[data-icon="add-surface"]')).toHaveCount(1);
    await expect(stackHeader.locator('svg[data-icon="zoom"]')).toHaveCount(1);
    await expect(stackHeader.locator('svg[data-icon="more"]')).toHaveCount(1);
    await expect(stackHeader.locator('svg[data-icon="tile-close"]')).toHaveCount(1);
    for (const tid of [
      `grid-stack-add-${t1.stackId}`,
      `grid-stack-maximize-${t1.stackId}`,
      `grid-stack-menu-${t1.stackId}`,
      `grid-stack-close-${t1.stackId}`,
    ]) {
      expect(await page.getByTestId(tid).innerText()).toBe("");
    }

    // Close active Webview -> returns to solo promotion
    await page.getByTestId(`grid-stack-close-${t1.stackId}`).click();
    await expect(page.getByTestId(`grid-stack-header-${t1.stackId}`)).toHaveCount(0);
    await expect(page.getByTestId("grid-solo-pane-actions")).toBeVisible();
  });

  /**
   * Proves: `GridStatusBar` omits raw debug IDs at rest, expands/collapses
   * `main`'s `StatusBar`, surfaces workspace/mux/surface IDs + shortcuts inside
   * the on-demand diagnostics popover, and opens/closes `QuakeTerminal` via the
   * `⌘J` launcher.
   *
   * Steps:
   * 1. Seed a workspace with a solo terminal tab and visit it at `1280×800`.
   * 2. Verify collapsed `grid-status-bar` shows `[⚙ Settings]`, `Expand status
   *    bar`, `quake-launcher`, and `grid-diagnostics-trigger`, with zero inline
   *    `mux:`, `rev `, `sfc_`, or `res_` strings.
   * 3. Click `grid-diagnostics-trigger` -> verify popover displays workspace
   *    slug/rev, mux health, surface/resource/terminal IDs, and
   *    `grid-shortcuts-trigger`; press `Escape` to close.
   * 4. Click `Expand status bar` -> verify `data-testid="status-bar"` mounts
   *    with `Collapse status bar`, then click `quake-launcher` to open the
   *    `QuakeTerminal` drawer and press `Escape` to close it.
   */
  test("GridStatusBar expands/collapses, hides debug IDs in diagnostics popover, and launches QuakeTerminal", async ({
    page,
    request,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const ws = await seedWorkspace(request, "parity-status", "Parity Status");
    const t1 = await seedTab(request, ws.id, ws.rev, "StatusTab", {
      kind: "terminal",
      title: "Shell",
      terminal: { cwd: "/tmp" },
    });

    await page.goto(`/workspace/${ws.slug}/${t1.tabId}`);

    const bar = page.getByTestId("grid-status-bar");
    await expect(bar).toHaveAttribute("data-expanded", "false");
    const restingCollapsed = await bar.innerText();
    expect(restingCollapsed).not.toContain("mux:");
    expect(restingCollapsed).not.toContain("rev ");
    expect(restingCollapsed).not.toContain("sfc_");
    expect(restingCollapsed).not.toContain("res_");

    // Diagnostics popover
    await page.getByTestId("grid-diagnostics-trigger").click();
    const popover = page.getByTestId("grid-diagnostics-popover");
    await expect(popover).toBeVisible();
    await expect(popover).toContainText(`${ws.slug} · rev`);
    await expect(popover).toContainText(t1.surfaceId);
    await expect(popover).toContainText("res_");
    await expect(page.getByTestId("grid-shortcuts-trigger")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(popover).toHaveCount(0);

    // Expand -> main StatusBar renders; Quake launcher opens drawer
    await page.getByRole("button", { name: "Expand status bar" }).click();
    await expect(bar).toHaveAttribute("data-expanded", "true");
    await expect(page.getByTestId("status-bar")).toBeVisible();
    await expect(page.getByRole("button", { name: "Collapse status bar" })).toBeVisible();

    await page.getByTestId("quake-launcher").click();
    await expect(page.getByTestId("quake-terminal")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("quake-terminal")).toHaveCount(0);

    // Collapse back
    await page.getByRole("button", { name: "Collapse status bar" }).click();
    await expect(bar).toHaveAttribute("data-expanded", "false");
  });

  /**
   * Proves: On mobile (`375×812`), solo `/workspace/$workspace/$tab` tabs omit
   * the 30px stack header, keep zero horizontal page overflow, and support
   * inline tab rename from the mobile top bar.
   *
   * Steps:
   * 1. Seed a workspace with a solo terminal tab titled `"Phone"` and navigate
   *    at `375×812`.
   * 2. Verify `grid-stack-header-*` is absent (`data-solo="true"`) and
   *    `document.documentElement.scrollWidth <= 375`.
   * 3. Tap `Rename tab Phone`, type `"PhoneRenamed"`, press `Enter`, and verify
   *    the updated tab title renders in the mobile top bar.
   */
  test("mobile (375x812) hides solo stack header, prevents overflow, and supports inline tab rename", async ({
    page,
    request,
  }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    const ws = await seedWorkspace(request, "parity-mob", "Parity Mobile");
    const t1 = await seedTab(request, ws.id, ws.rev, "Phone", {
      kind: "terminal",
      title: "Shell",
      terminal: { cwd: "/tmp" },
    });

    await page.goto(`/workspace/${ws.slug}/${t1.tabId}`);
    await expect(page.getByTestId(`grid-stack-${t1.stackId}`)).toHaveAttribute("data-solo", "true");
    await expect(page.getByTestId(`grid-stack-header-${t1.stackId}`)).toHaveCount(0);

    const scrollW = await page.evaluate(() => document.documentElement.scrollWidth);
    expect(scrollW).toBeLessThanOrEqual(375);

    const heading = page.getByTestId("workspace-tab-heading");
    await heading.getByRole("button", { name: "Rename tab Phone" }).click();
    const input = page.getByRole("textbox", { name: "Tab name" });
    await input.fill("PhoneRenamed");
    const renameResp = page.waitForResponse(
      (r) => r.url().includes(`/tabs/${t1.tabId}/update`) && r.request().method() === "POST",
    );
    await page.keyboard.press("Enter");
    await renameResp;

    await expect(heading.getByRole("button", { name: "Rename tab PhoneRenamed" })).toBeVisible();
  });
});
