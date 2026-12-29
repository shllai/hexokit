import { test, expect, type Page } from "@playwright/test";
import { mockStateSocket } from "./_state-socket-mock";

/**
 * Persistence of the root-mounted TopBar across pure Grid routes (`/`,
 * `/workspace/$workspace`, `/workspace/$workspace/$tab`) and NotFound fallbacks
 * for retired tmux (`/legacy-server`, `/legacy-server/0`) and board
 * (`/board/work`) URLs.
 *
 * Shared setup: `beforeEach` stubs `/api/grid/host`, `/api/grid/workspaces/*`,
 * `/api/servers`, `/ws/grid/terminals`, and `/ws/state` so navigation transitions
 * run deterministically without spawning hexomuxd.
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
            slug: "alpha",
            name: "Alpha",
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
          slug: "alpha",
          name: "Alpha",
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

const brand = (page: Page) => page.getByLabel("HexoKit home");

test.describe("TopBar persistence across pure Grid routes", () => {
  test.beforeEach(async ({ page }) => {
    await mockBackend(page);
  });

  /**
   * Proves: across Host (`/`) → Grid workspace (`/workspace/alpha/...`) →
   * Host (`/`) navigation, the persistent TopBar remains mounted and its
   * route-derived heading updates cleanly.
   *
   * Steps:
   * 1. Navigate to `/` and assert the `Host` heading and `HexoKit home` link are visible.
   * 2. Click the `alpha` Grid workspace card and assert URL `/workspace/alpha/...`
   *    and the `Webview` tab heading appear while `HexoKit home` stays visible.
   * 3. Click `HexoKit home` and assert URL `/` and `Host` heading return.
   */
  test("the persistent bar stays present and updates across / → /workspace/$slug → /", async ({
    page,
  }) => {
    await page.goto("/");
    await expect(page.getByLabel("Host", { exact: true })).toBeVisible({ timeout: 10_000 });
    await expect(brand(page)).toBeVisible();

    await page.getByTestId("grid-workspace-card-alpha").click();
    await expect(page).toHaveURL(new RegExp(`/workspace/alpha(?:/${TAB_ID})?$`));
    await expect(page.getByTestId("workspace-tab-heading")).toBeVisible({ timeout: 10_000 });
    await expect(brand(page)).toBeVisible();
    await expect(page.getByLabel("Host", { exact: true })).toHaveCount(0);

    await brand(page).click();
    await expect(page).toHaveURL(/\/$/);
    await expect(page.getByLabel("Host", { exact: true })).toBeVisible();
    await expect(brand(page)).toBeVisible();
  });

  /**
   * Proves: retired legacy tmux URLs (`/legacy-server`, `/legacy-server/0`)
   * and retired board URLs (`/board/work`) render `NotFoundPage` below the
   * persistent TopBar with the `Host` fallback heading and zero redirect loops.
   *
   * Steps:
   * 1. Visit `/legacy-server`, `/legacy-server/0`, and `/board/work`.
   * 2. Assert `Page not found`, `Host` heading, and `HexoKit home` link render on each.
   */
  test("legacy tmux and board URLs render NotFoundPage below persistent TopBar", async ({
    page,
  }) => {
    for (const legacyPath of ["/legacy-server", "/legacy-server/0", "/board/work"]) {
      await page.goto(legacyPath);
      await expect(page.getByText("Page not found")).toBeVisible({ timeout: 10_000 });
      await expect(page.getByLabel("Host", { exact: true })).toBeVisible();
      await expect(brand(page)).toBeVisible();
    }
  });
});
