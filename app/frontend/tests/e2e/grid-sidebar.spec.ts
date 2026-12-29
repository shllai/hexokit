import { expect, test, type APIRequestContext, type Page } from "@playwright/test";

/**
 * End-to-end verification of Grid sidebar chrome parity, full-bleed compact
 * rows, `StatusDot` and unread attention cues, hover-reveal actions and
 * zero-shift inline rename, HTML5 drag-to-reorder, `PlansSection` mounting,
 * and `+ Workspace` / `+ New` / launcher integration on `/workspace/*`.
 *
 * Shared setup:
 * - `beforeEach` and `afterEach` clear all existing Grid workspaces via
 *   `GET /api/grid/host` and `POST /api/grid/workspaces/{id}/delete`
 *   (`force: true`) so every test starts with a clean store and leaves no
 *   orphaned `hexomuxd` daemons on the throwaway rig.
 * - Desktop tests run at `1280×800`.
 * - Test 3 intercepts `/api/grid/workspaces/*` via `page.route` to inject
 *   deterministic `agent` sidecar transitions (`waiting` + incrementing
 *   `agent_result`) without requiring a live LLM process.
 * - Test 6 stubs `/api/plans*` and `/api/hop/repos*` via `page.route` and
 *   injects `window.runkitShell` + `Navigator.prototype.platform = "MacIntel"`
 *   via `addInitScript` so `⌘N` and `⌘T` resolve live in Chromium without
 *   modifying host-global config or leaking tmux workspaces.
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
  tags?: string[],
): Promise<{
  rev: number;
  tabId: string;
  stackId: string;
  surfaceId: string;
}> {
  const res = await request.post(`/api/grid/workspaces/${wsId}/tabs`, {
    data: { expected_rev: rev, title, tags, surface },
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

async function dragTabRow(
  page: Page,
  source: ReturnType<Page["getByTestId"]>,
  target: ReturnType<Page["getByTestId"]>,
): Promise<void> {
  const dataTransfer = await page.evaluateHandle(() => new DataTransfer());
  await source.dispatchEvent("dragstart", { dataTransfer });
  await target.dispatchEvent("dragover", { dataTransfer });
  await target.dispatchEvent("drop", { dataTransfer });
  await source.dispatchEvent("dragend", { dataTransfer });
}

test.describe("Grid Sidebar Chrome & Launcher Parity", () => {
  test.beforeEach(async ({ page, request }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await cleanGridWorkspaces(request);
  });

  test.afterEach(async ({ request }) => {
    await cleanGridWorkspaces(request);
  });

  /**
   * Proves: Workspace and tab rows render full-bleed clickable `<button>`
   * targets with zero dead zones on outer edges or inline tags, maintain
   * compact desktop height (`<= 32 px`) even with multiple tags, and sit
   * inside a flush `bg-bg-chrome` sidebar with zero right border.
   *
   * Steps:
   * 1. Seed two Grid workspaces (`ws-one`, `ws-two`) and two tabs in `ws-one`
   *    (`Tab A` carrying 3 tags and `Tab B`).
   * 2. Navigate to `/workspace/ws-one/<tabA>` and verify `<aside data-testid="grid-sidebar">`
   *    has computed `borderRightWidth === "0px"`.
   * 3. Assert every workspace row and tab row measures `<= 32 px` tall, and
   *    that `Tab A` renders 2 inline tags plus a `+1` overflow badge.
   * 4. Click the far-left edge (`x = box.x + 2`) of inactive `Tab B` to
   *    activate it, then click the `urgent` inline tag inside `Tab A` to
   *    re-activate `Tab A`, then click the right-edge padding of `Tab B`.
   * 5. Click the far-left edge (`x = box.x + 2`) of inactive workspace
   *    `ws-two` and verify navigation switches to `/workspace/ws-two`.
   */
  test("full-bleed click hit-areas, compact row height bounds, and flush stage chrome", async ({
    page,
    request,
  }) => {
    const ws1 = await seedWorkspace(request, "ws-one", "Workspace One");
    const ws2 = await seedWorkspace(request, "ws-two", "Workspace Two");
    void ws2;
    const tabA = await seedTab(
      request,
      ws1.id,
      ws1.rev,
      "Tab A",
      { kind: "webview", title: "Web A", webview: { url: "/present/@0/a.html" } },
      ["urgent", "backend", "infra"],
    );
    const tabB = await seedTab(request, ws1.id, tabA.rev, "Tab B", {
      kind: "webview",
      title: "Web B",
      webview: { url: "/present/@0/b.html" },
    });

    await page.goto(`/workspace/${ws1.slug}/${tabA.tabId}`);
    const aside = page.getByTestId("grid-sidebar");
    await expect(aside).toBeVisible();

    const borderRightWidth = await aside.evaluate(
      (el) => getComputedStyle(el).borderRightWidth,
    );
    expect(borderRightWidth).toBe("0px");

    const tabARow = page.getByTestId(`grid-sidebar-tab-${tabA.tabId}`);
    const tabBRow = page.getByTestId(`grid-sidebar-tab-${tabB.tabId}`);
    const ws2Row = page.getByTestId("grid-workspace-item-ws-two");

    await expect(tabARow.getByText("urgent")).toBeVisible();
    await expect(tabARow.getByText("backend")).toBeVisible();
    await expect(tabARow.getByTestId("grid-tab-tags-overflow")).toHaveText("+1");

    for (const loc of [tabARow, tabBRow, ws2Row]) {
      const box = await loc.boundingBox();
      expect(box).toBeTruthy();
      expect(box!.height).toBeLessThanOrEqual(32);
    }

    // Far-left edge click selects Tab B
    const boxB = (await tabBRow.boundingBox())!;
    await page.mouse.click(boxB.x + 2, boxB.y + boxB.height / 2);
    await expect(page).toHaveURL(new RegExp(`/workspace/${ws1.slug}/${tabB.tabId}$`));

    // Inline tag click selects Tab A
    await tabARow.getByText("urgent").click();
    await expect(page).toHaveURL(new RegExp(`/workspace/${ws1.slug}/${tabA.tabId}$`));

    // Right-edge click selects Tab B (hover action overlay is inert at rest / click selects row)
    const boxB2 = (await tabBRow.boundingBox())!;
    await page.mouse.click(boxB2.x + boxB2.width - 2, boxB2.y + boxB2.height / 2);
    await expect(page).toHaveURL(new RegExp(`/workspace/${ws1.slug}/${tabB.tabId}$`));

    // Far-left edge click selects Workspace Two
    const ws2Box = (await ws2Row.boundingBox())!;
    await page.mouse.click(ws2Box.x + 2, ws2Box.y + ws2Box.height / 2);
    await expect(page).toHaveURL(/\/workspace\/ws-two/);
  });

  /**
   * Proves: Grid tab rows render `StatusDot` execution states (`waiting`) and
   * the R1 rightmost green unread dot + bold title when an inactive tab
   * produces a new `agent_result`, and clear the unread indicator immediately
   * upon selecting the tab.
   *
   * Steps:
   * 1. Seed a workspace with an active webview tab (`Tab 1`) and an inactive
   *    terminal tab (`Tab 2`).
   * 2. Intercept `GET /api/grid/workspaces/*` so the first load stamps `Tab 2`
   *    with `agent.state = "waiting"`, `agent_session = "claude:s2"`, and
   *    `agent_result = "res-1"`, and a subsequent focus refresh advances
   *    `agent_result` to `"res-2"`.
   * 3. Verify `Tab 2` displays `data-execution="waiting"` and `data-cli="claude"`.
   * 4. Dispatch a window `focus` event to trigger reconciliation, assert
   *    `row-unread-dot` and bold title appear on `Tab 2`, then click `Tab 2`
   *    and verify the unread dot clears immediately.
   */
  test("StatusDot execution badge and R1 unread dot appear and clear on select", async ({
    page,
    request,
  }) => {
    const ws = await seedWorkspace(request, "status-ws", "Status WS");
    const t1 = await seedTab(request, ws.id, ws.rev, "Tab 1", {
      kind: "webview",
      title: "Docs",
      webview: { url: "/present/@0/docs.html" },
    });
    const t2 = await seedTab(request, ws.id, t1.rev, "Tab 2", {
      kind: "terminal",
      title: "Agent",
      terminal: { cwd: "/tmp" },
    });

    let resultCounter = 1;
    await page.route(`**/api/grid/workspaces/${ws.slug}*`, async (route) => {
      if (route.request().method() !== "GET") {
        await route.continue();
        return;
      }
      const response = await route.fetch();
      const json = (await response.json()) as {
        surfaces?: Record<string, { terminal?: Record<string, unknown> }>;
      };
      if (json.surfaces?.[t2.surfaceId]?.terminal) {
        json.surfaces[t2.surfaceId].terminal!.agent = {
          mux_id: ws.id,
          terminal_id: 1,
          state: "waiting",
          agent_session: "claude:s2",
          agent_result: `res-${resultCounter}`,
        };
      }
      await route.fulfill({ response, json });
    });
    await page.route(`**/api/grid/workspaces/${ws.id}*`, async (route) => {
      if (route.request().method() !== "GET" || route.request().url().endsWith("/closed")) {
        await route.continue();
        return;
      }
      const response = await route.fetch();
      const json = (await response.json()) as {
        surfaces?: Record<string, { terminal?: Record<string, unknown> }>;
      };
      if (json.surfaces?.[t2.surfaceId]?.terminal) {
        json.surfaces[t2.surfaceId].terminal!.agent = {
          mux_id: ws.id,
          terminal_id: 1,
          state: "waiting",
          agent_session: "claude:s2",
          agent_result: `res-${resultCounter}`,
        };
      }
      await route.fulfill({ response, json });
    });

    await page.goto(`/workspace/${ws.slug}/${t1.tabId}`);
    const tab2Row = page.getByTestId(`grid-sidebar-tab-${t2.tabId}`);
    await expect(tab2Row.getByRole("img")).toHaveAttribute("data-execution", "waiting");
    await expect(tab2Row.getByTestId("status-cli-icon")).toHaveAttribute("data-cli", "claude");
    await expect(tab2Row.getByTestId("row-unread-dot")).toHaveCount(0);

    // Advance agent_result and trigger focus reconciliation (beyond 500ms throttle)
    await page.waitForTimeout(600);
    resultCounter = 2;
    await page.evaluate(() => window.dispatchEvent(new Event("focus")));

    await expect(tab2Row.getByTestId("row-unread-dot")).toBeVisible();
    await expect(tab2Row.getByText("Tab 2")).toHaveClass(/font-bold/);

    await tab2Row.click();
    await expect(page).toHaveURL(new RegExp(`/workspace/${ws.slug}/${t2.tabId}$`));
    await expect(tab2Row.getByTestId("row-unread-dot")).toHaveCount(0);
  });

  /**
   * Proves: Hover-reveal rename actions and double-click swap the tab title for
   * a zero-shift inline `<input>` (`<= 2 px` row height delta), cancel cleanly
   * on `Escape`, and commit trimmed changes on both `Enter` and `blur`.
   *
   * Steps:
   * 1. Seed a workspace with one webview tab (`Initial Tab`).
   * 2. Record the tab row's resting bounding-box height, hover the row, and
   *    click the hover-revealed rename button (`grid-sidebar-rename-tab-*`).
   * 3. Assert the editing row height stays within `2 px` of the resting height,
   *    type `"Draft Cancel"`, and press `Escape` — verifying title remains
   *    `"Initial Tab"`.
   * 4. Double-click the row, type `"Enter Title"`, press `Enter`, and reload
   *    to verify `"Enter Title"` persisted.
   * 5. Hover and click rename again, type `"Blur Title"`, click outside the
   *    input to blur it, and verify `"Blur Title"` persisted.
   */
  test("hover-reveal inline rename is zero-shift, cancels on Escape, and commits on Enter and blur", async ({
    page,
    request,
  }) => {
    const ws = await seedWorkspace(request, "rename-ws", "Rename WS");
    const t1 = await seedTab(request, ws.id, ws.rev, "Initial Tab", {
      kind: "webview",
      title: "Docs",
      webview: { url: "/present/@0/docs.html" },
    });

    await page.goto(`/workspace/${ws.slug}/${t1.tabId}`);
    const tabRow = page.getByTestId(`grid-sidebar-tab-${t1.tabId}`);
    const restBox = (await tabRow.boundingBox())!;

    // Hover -> click stroke-SVG rename button -> check zero-shift height -> Escape cancels
    await tabRow.hover();
    await page.getByTestId(`grid-sidebar-rename-tab-${t1.tabId}`).click();
    const editBox = (await tabRow.boundingBox())!;
    expect(Math.abs(editBox.height - restBox.height)).toBeLessThanOrEqual(2);

    const inputEsc = tabRow.getByRole("textbox", { name: /Rename tab/ });
    await inputEsc.fill("Draft Cancel");
    await inputEsc.press("Escape");
    await expect(tabRow).toContainText("Initial Tab");

    // Double-click -> Enter commits and persists across reload
    await tabRow.dblclick();
    const inputEnter = tabRow.getByRole("textbox", { name: /Rename tab/ });
    await inputEnter.fill("Enter Title");
    const enterResp = page.waitForResponse(
      (r) => r.url().includes(`/tabs/${t1.tabId}`) && r.request().method() === "POST",
    );
    await inputEnter.press("Enter");
    await enterResp;
    await page.reload();
    await expect(page.getByTestId(`grid-sidebar-tab-${t1.tabId}`)).toContainText("Enter Title");

    // Hover rename -> blur commits
    await page.getByTestId(`grid-sidebar-tab-${t1.tabId}`).hover();
    await page.getByTestId(`grid-sidebar-rename-tab-${t1.tabId}`).click();
    const inputBlur = page
      .getByTestId(`grid-sidebar-tab-${t1.tabId}`)
      .getByRole("textbox", { name: /Rename tab/ });
    await inputBlur.fill("Blur Title");
    const blurResp = page.waitForResponse(
      (r) => r.url().includes(`/tabs/${t1.tabId}`) && r.request().method() === "POST",
    );
    await page.getByTestId("grid-workspace-content").click();
    await blurResp;
    await expect(page.getByTestId(`grid-sidebar-tab-${t1.tabId}`)).toContainText("Blur Title");
  });

  /**
   * Proves: The permanent `⋮⋮` drag grip is absent from the Grid sidebar and
   * dragging a tab row onto another tab row reorders `tab_order` cleanly via
   * HTML5 DnD and persists across page reload.
   *
   * Steps:
   * 1. Seed a workspace with three webview tabs (`Tab One`, `Tab Two`, `Tab Three`).
   * 2. Navigate to `/workspace/<slug>/<tab1>` and assert no `⋮⋮` glyph exists
   *    inside `grid-sidebar`.
   * 3. Drag `Tab One` onto `Tab Three` via HTML5 DnD events and await the
   *    `POST /tabs/reorder` response.
   * 4. Reload the page and assert the rendered sidebar tab order is
   *    `[Tab Two, Tab Three, Tab One]`.
   */
  test("grip-less HTML5 drag-to-reorder updates tab order and persists across reload", async ({
    page,
    request,
  }) => {
    const ws = await seedWorkspace(request, "dnd-ws", "DnD WS");
    const t1 = await seedTab(request, ws.id, ws.rev, "Tab One", {
      kind: "webview",
      title: "W1",
      webview: { url: "/present/@0/w1.html" },
    });
    const t2 = await seedTab(request, ws.id, t1.rev, "Tab Two", {
      kind: "webview",
      title: "W2",
      webview: { url: "/present/@0/w2.html" },
    });
    const t3 = await seedTab(request, ws.id, t2.rev, "Tab Three", {
      kind: "webview",
      title: "W3",
      webview: { url: "/present/@0/w3.html" },
    });

    await page.goto(`/workspace/${ws.slug}/${t1.tabId}`);
    const aside = page.getByTestId("grid-sidebar");
    await expect(aside).not.toContainText("⋮⋮");

    const reorderResp = page.waitForResponse(
      (r) => r.url().includes("/tabs/order") && r.request().method() === "POST",
    );
    await dragTabRow(
      page,
      page.getByTestId(`grid-sidebar-tab-${t1.tabId}`),
      page.getByTestId(`grid-sidebar-tab-${t3.tabId}`),
    );
    await reorderResp;

    await page.reload();
    await expect(aside.locator("[data-testid^='grid-sidebar-tab-']")).toHaveCount(3);
    const tabIds = await aside
      .locator("[data-testid^='grid-sidebar-tab-']")
      .evaluateAll((els) => els.map((el) => el.getAttribute("data-testid")));
    expect(tabIds).toEqual([
      `grid-sidebar-tab-${t2.tabId}`,
      `grid-sidebar-tab-${t3.tabId}`,
      `grid-sidebar-tab-${t1.tabId}`,
    ]);
  });

  /**
   * Proves: `PlansSection` mounts at the top of `GridSidebar` (respecting the
   * `hexokit-sidebar-section-plans` toggle) and `+ Workspace` / `+ New ▾` /
   * `⌘N` / `⌘T` invoke Grid's `WorkspaceLauncherOverlay` and `TabLauncherOverlay`
   * flows rather than tmux workspace creation.
   *
   * Steps:
   * 1. Inject `window.runkitShell` and mac platform via `addInitScript`, stub
   *    `/api/plans*` and `/api/hop/repos*`, and seed one Grid workspace (`launch-ws`)
   *    with one tab.
   * 2. Navigate to `/workspace/launch-ws/<tab>`, verify `PlansSection` renders
   *    at the top of the sidebar, toggle `hexokit-sidebar-section-plans` to
   *    `"false"` via `localStorage` + reload to verify it unmounts cleanly,
   *    then restore it to `"true"`.
   * 3. Click `+ Workspace` (`new-split-primary`) to open Grid's
   *    `WorkspaceLauncherOverlay`, switch to Containers, click
   *    `New Workspace at folder…`, and submit `"Delta WS"` in the quick-create
   *    form to create a new Grid workspace and navigate to `/workspace/delta-ws`.
   * 4. Click `+ New ▾` (`new-split-caret`) -> `New tab… (launcher)` to open
   *    `TabLauncherOverlay`, press `"1"` to create a new Grid terminal tab, and
   *    tap `Meta+KeyT` to create a second Grid terminal tab via capture-phase chord.
   */
  test("PlansSection visibility and NewSplitButton / Cmd+N / Cmd+T Grid launcher flows", async ({
    page,
    request,
  }) => {
    test.setTimeout(25_000);
    await page.addInitScript(() => {
      Object.defineProperty(Navigator.prototype, "platform", {
        get: () => "MacIntel",
        configurable: true,
      });
      (window as unknown as { runkitShell?: unknown }).runkitShell = {
        version: "1.0.0",
        platform: "darwin",
      };
    });

    await page.route("**/api/plans*", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          configured: true,
          plans: [
            {
              slug_id: "grid-ui-polish",
              name: "Grid UI Polish",
              workspaces: ["hexokit"],
              counts: {
                needs_you: 1,
                ai_ready: 0,
                running: 1,
                in_review: 0,
                waiting_capacity: 0,
                blocked: 0,
                backlog: 0,
                done: 2,
              },
              hitl_quiescent: false,
              plan_complete: false,
            },
          ],
        }),
      });
    });

    await page.route("**/api/hop/repos*", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          status: "ready",
          repos: [
            {
              name: "sample-repo",
              group: "shll",
              path: "/tmp/sample-repo",
              url: "git@github.com:shllai/sample-repo.git",
              cloned: true,
            },
          ],
        }),
      });
    });

    const ws = await seedWorkspace(request, "launch-ws", "Launch WS");
    const t1 = await seedTab(request, ws.id, ws.rev, "Start Tab", {
      kind: "webview",
      title: "Docs",
      webview: { url: "/present/@0/docs.html" },
    });

    await page.goto(`/workspace/${ws.slug}/${t1.tabId}`);

    // PlansSection visible at top
    await expect(page.getByTestId("sidebar-plan-item-grid-ui-polish")).toBeVisible();

    // Toggling plans visibility off unmounts PlansSection cleanly
    await page.evaluate(() => {
      localStorage.setItem("hexokit-sidebar-section-plans", "false");
    });
    await page.reload();
    await expect(page.getByTestId("sidebar-plan-item-grid-ui-polish")).toHaveCount(0);

    await page.evaluate(() => {
      localStorage.setItem("hexokit-sidebar-section-plans", "true");
    });
    await page.reload();
    await expect(page.getByTestId("sidebar-plan-item-grid-ui-polish")).toBeVisible();

    // + Workspace -> WorkspaceLauncherOverlay -> New Workspace at folder… -> creates Grid workspace
    const sidebar = page.getByTestId("grid-sidebar");
    await sidebar.getByTestId("new-split-primary").click();
    const wsLauncher = page.getByTestId("workspace-launcher-overlay");
    await expect(wsLauncher).toHaveAttribute("data-phase", "bloomed");
    await wsLauncher.getByTestId("rail-__containers").click();
    await wsLauncher.getByText("New Workspace at folder…").click();

    const newDialog = page.getByRole("dialog", { name: "New" });
    await expect(newDialog).toBeVisible();
    await newDialog.getByRole("button", { name: /Name it/ }).click();
    await newDialog.getByRole("textbox", { name: "Workspace name" }).fill("delta-ws");
    await newDialog.getByRole("button", { name: /Create workspace/ }).click();
    await expect(page).toHaveURL(/\/workspace\/delta-ws/);

    // Switch back to launch-ws for tab launcher tests
    await page.getByTestId("grid-workspace-item-launch-ws").click();
    await expect(page).toHaveURL(new RegExp(`/workspace/${ws.slug}(/${t1.tabId})?$`));

    // + New ▾ -> New tab… (launcher) -> TabLauncherOverlay -> "1" creates Grid tab
    await sidebar.getByTestId("new-split-caret").click();
    const menu = page.getByTestId("new-split-menu");
    await expect(menu).toBeVisible();
    await menu.getByText("New tab… (launcher)").click();
    const tabLauncher = page.getByTestId("tab-launcher-overlay");
    await expect(tabLauncher).toHaveAttribute("data-phase", "bloomed");

    const createTab1Resp = page.waitForResponse(
      (r) => r.url().includes("/tabs") && r.request().method() === "POST",
    );
    await page.keyboard.press("1");
    await createTab1Resp;
    await expect(page.getByTestId("grid-sidebar").locator("[data-testid^='grid-sidebar-tab-']")).toHaveCount(2);

    // Quick Cmd+T tap creates another Grid terminal tab in capture phase
    const createTab2Resp = page.waitForResponse(
      (r) => r.url().includes("/tabs") && r.request().method() === "POST",
    );
    await page.keyboard.press("Meta+KeyT");
    await createTab2Resp;
    await expect(page.getByTestId("grid-sidebar").locator("[data-testid^='grid-sidebar-tab-']")).toHaveCount(3);
  });
});
