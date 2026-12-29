import { test, expect, type Page } from "@playwright/test";
import { mockStateSocket } from "./_state-socket-mock";

/**
 * Verifies the top-bar `RefreshButton` on a Grid workspace route: it renders
 * in-bar before the always-present overflow chevron (`More controls`) with
 * retired chrome (theme/help/bell/dot) absent from the bar, and clicking it
 * performs a genuine `window.location.reload()`.
 *
 * Shared setup: `beforeEach` mocks `/api/grid/host`, `/api/grid/workspaces/*`,
 * `/api/servers`, `/ws/grid/terminals`, and `/ws/state`, then navigates to
 * `/workspace/default`.
 */

const WS_ID = "ws_01JH8888888888888888888888";
const TAB_ID = "tab_01JH8888888888888888888888";
const SFC_ID = "sfc_01JH8888888888888888888888";
const RES_ID = "res_01JH8888888888888888888888";

async function mockBackend(page: Page): Promise<void> {
  await page.routeWebSocket(/\/ws\/grid\/terminals/, () => {});
  await page.route("**/api/servers", (route) =>
    route.fulfill({ status: 200, contentType: "application/json", body: "[]" }),
  );
  await page.route("**/api/grid/host", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        store_state: "ok",
        host: {
          schema_version: 1,
          rev: 1,
          updated_at: "2026-12-29T00:00:00Z",
          workspace_order: [WS_ID],
          workspaces: {},
        },
        workspaces: [
          {
            id: WS_ID,
            slug: "default",
            name: "Default",
            mux_id: WS_ID,
            store_state: "ok",
            tab_count: 1,
            mux_running: false,
          },
        ],
      }),
    }),
  );
  await page.route("**/api/grid/workspaces/*", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        store_state: "ok",
        workspace: {
          schema_version: 1,
          rev: 1,
          updated_at: "2026-12-29T00:00:00Z",
          id: WS_ID,
          slug: "default",
          name: "Default",
          mux_id: WS_ID,
          tab_order: [TAB_ID],
          tabs: {
            [TAB_ID]: {
              id: TAB_ID,
              title: "Webview",
              focused_stack_id: "stk_1",
              layout: {
                type: "stack",
                id: "stk_1",
                active_surface_id: SFC_ID,
                surface_ids: [SFC_ID],
              },
            },
          },
          surfaces: {
            [SFC_ID]: { id: SFC_ID, kind: "webview", resource_id: RES_ID, title: "Webview" },
          },
          resources: {
            [RES_ID]: { id: RES_ID, kind: "webview", webview: { url: "about:blank" } },
          },
        },
        surfaces: {
          [SFC_ID]: { id: SFC_ID, kind: "webview", resource_id: RES_ID, state: "ready" },
        },
        daemons: { [WS_ID]: { mux_id: WS_ID, reachable: false } },
      }),
    }),
  );
  await page.route("**/api/grid/workspaces/*/closed", (route) =>
    route.fulfill({ status: 200, contentType: "application/json", body: '{"entries":[]}' }),
  );
  await mockStateSocket(page, { sessions: "[]" });
}

const refreshButton = (page: Page) => page.getByRole("button", { name: "Refresh page" });

test.describe("Top-bar RefreshButton", () => {
  test.beforeEach(async ({ page }) => {
    await mockBackend(page);
    await page.goto(`/workspace/default/${TAB_ID}`);
    await expect(page.getByTestId("workspace-tab-heading")).toBeVisible({ timeout: 10_000 });
  });

  /**
   * Proves: on a Grid workspace route at 1280×800, `Refresh page` renders
   * in-bar before `More controls` (the trailing exempt block), with theme,
   * help, bell, and status dot absent from the top bar.
   *
   * Steps:
   * 1. Set viewport to 1280×800 and assert `Refresh page` is visible.
   * 2. Inspect `data-testid="top-bar-right"` in the DOM to verify ordering
   *    (Refresh → chevron last) and absence of retired chrome.
   */
  test("renders refresh before the right-most chevron, with theme/help/bell/dot gone from the bar", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await expect(refreshButton(page)).toBeVisible();

    const order = await page.evaluate(() => {
      const cluster = document.querySelector('[data-testid="top-bar-right"]');
      if (!cluster) return "no-cluster";
      if (cluster.querySelector('button[aria-label$=" theme"]')) return "theme-still-in-bar";
      if (cluster.querySelector('a[aria-label^="Help"]')) return "help-still-in-bar";
      if (cluster.querySelector('button[aria-label^="Notifications"]')) return "bell-still-in-bar";
      if (cluster.querySelector('[role="status"]')) return "dot-still-in-bar";
      const refresh = document.querySelector('button[aria-label="Refresh page"]');
      const chevron = document.querySelector('button[aria-label="More controls"]');
      if (!refresh || !chevron) return "missing";
      const FOLLOWING = Node.DOCUMENT_POSITION_FOLLOWING;
      const follows = (a: Element, b: Element) =>
        Boolean(a.compareDocumentPosition(b) & FOLLOWING);
      if (!follows(refresh, chevron)) return "refresh-not-before-chevron";
      return cluster.lastElementChild?.contains(chevron) ? "pyramid" : "chevron-not-last";
    });
    expect(order).toBe("pyramid");
  });

  /**
   * Proves: clicking `Refresh page` triggers a full browser reload
   * (`window.location.reload()`), discarding transient JS globals.
   *
   * Steps:
   * 1. Set `window.__refreshMarker = true`.
   * 2. Click `Refresh page` and wait for the `load` event.
   * 3. Assert `Refresh page` reappears and `window.__refreshMarker` is undefined.
   */
  test("clicking the refresh button reloads the page", async ({ page }) => {
    await page.evaluate(() => {
      (window as unknown as { __refreshMarker?: boolean }).__refreshMarker = true;
    });
    await Promise.all([page.waitForEvent("load"), refreshButton(page).click()]);
    await expect(refreshButton(page)).toBeVisible({ timeout: 10_000 });
    expect(
      await page.evaluate(
        () => (window as unknown as { __refreshMarker?: boolean }).__refreshMarker,
      ),
    ).toBeUndefined();
  });
});
