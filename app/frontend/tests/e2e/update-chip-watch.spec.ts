import { test, expect, type Locator, type Page } from "@playwright/test";
import { mockStateSocket } from "./_state-socket-mock";

async function openCommandPalette(page: Page): Promise<Locator> {
  const input = page.getByPlaceholder(/Type a command/i);
  const chords = ["Meta+k", "Shift+Control+k", "Control+k"];
  for (let round = 0; round < 2; round++) {
    await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
    for (const chord of chords) {
      await page.keyboard.press(chord);
      const opened = await input
        .waitFor({ state: "visible", timeout: 1_500 })
        .then(() => true)
        .catch(() => false);
      if (opened) return input;
    }
  }
  await expect(input).toBeVisible({ timeout: 5_000 });
  return input;
}

// Mocked workspace + daemon-job spec: `setupUpdateWatchMock` runs before each
// navigation — `/api/servers` returns a user workspace (`work`) plus the
// `rk-daemon` system workspace, `/ws/terminals` is accepted and held silent,
// `/ws/state` replays a released Homebrew daemon (`version: "3.44.0"`,
// `brew: true`), optional `update-available` verdict (`hexokit 3.44.0 →
// 3.45.0`), and per-server sessions including `rk-daemon`'s `rk-jobs:update`
// window (`@5`), and `POST /api/update` records calls and fulfills `202` with
// the `watch` target (`rk-daemon`, `rk-jobs`, `update`, `@5`). No real update
// or daemon restart runs on the rig, and no host-global state is mutated.

type UpdateWatchMockHandle = {
  posts: Array<Record<string, unknown>>;
};

const MINOR_UPDATE_PAYLOAD = {
  tools: [{ tool: "hexokit", current: "3.44.0", latest: "3.45.0", updateAvailable: true, notable: true }],
  key: "hexokit@3.45.0",
  current: "3.44.0",
  latest: "3.45.0",
};

const WORK_SESSIONS = JSON.stringify([
  {
    name: "main",
    windows: [
      {
        windowId: "@1",
        index: 0,
        name: "shell",
        worktreePath: "/tmp/work",
        activity: "idle",
        isActiveWindow: true,
        activityTimestamp: 0,
      },
    ],
  },
]);

const DAEMON_SESSIONS = JSON.stringify([
  {
    name: "rk-daemon",
    windows: [
      {
        windowId: "@1",
        index: 0,
        name: "serve",
        worktreePath: "/tmp",
        activity: "active",
        isActiveWindow: true,
        activityTimestamp: 0,
      },
    ],
  },
  {
    name: "rk-jobs",
    windows: [
      {
        windowId: "@5",
        index: 0,
        name: "update",
        worktreePath: "/tmp",
        activity: "active",
        isActiveWindow: true,
        activityTimestamp: 0,
      },
    ],
  },
]);

async function setupUpdateWatchMock(
  page: Page,
  { withAmbientUpdate = true }: { withAmbientUpdate?: boolean } = {},
): Promise<UpdateWatchMockHandle> {
  const handle: UpdateWatchMockHandle = { posts: [] };

  await page.routeWebSocket(/\/ws\/grid\/terminals/, () => {});
  await page.route("**/api/grid/host", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        store_state: "ok",
        host: { schema_version: 1, rev: 1, updated_at: "", workspace_order: ["ws_work"], workspaces: {} },
        workspaces: [
          {
            id: "ws_work",
            slug: "work",
            name: "Work",
            mux_id: "ws_work",
            store_state: "ok",
            tab_count: 0,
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
          updated_at: "",
          id: "ws_work",
          slug: "work",
          name: "Work",
          mux_id: "ws_work",
          tab_order: [],
          tabs: {},
          surfaces: {},
          resources: {},
        },
        surfaces: {},
        daemons: { ws_work: { mux_id: "ws_work", reachable: false } },
      }),
    }),
  );
  await page.route("**/api/grid/workspaces/*/closed", (route) =>
    route.fulfill({ status: 200, contentType: "application/json", body: '{"entries":[]}' }),
  );
  await page.route("**/api/servers", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify([
        { name: "rk-daemon", sessionCount: 2, protected: true, managed: true },
      ]),
    }),
  );
  await page.route("**/api/update", async (route) => {
    const body = (route.request().postDataJSON() ?? {}) as Record<string, unknown>;
    handle.posts.push(body);
    await route.fulfill({
      status: 202,
      contentType: "application/json",
      body: JSON.stringify({
        status: "updating",
        watch: { server: "rk-daemon", session: "rk-jobs", window: "update", window_id: "@5" },
      }),
    });
  });

  await mockStateSocket(page, {
    sessionsByServer: {
      work: WORK_SESSIONS,
      "rk-daemon": DAEMON_SESSIONS,
    },
    version: { version: "3.44.0", boot: "b1", brew: true },
    ...(withAmbientUpdate ? { updateAvailable: MINOR_UPDATE_PAYLOAD } : {}),
  });

  return handle;
}

test.describe("UpdateChip click-to-watch navigation", () => {
  /**
   * Proves: clicking the top-bar UpdateChip (desktop) starts the update, keeps
   * the initial Watch toast, transitions the chip to an enabled `updating…`
   * link carrying the `rk-jobs:update` watch label, and clicking `updating…`
   * navigates straight to `/workspace` without firing a second POST.
   *
   * Steps:
   * 1. Install the mocked Grid workspace + `rk-daemon` state and navigate to `/`.
   * 2. Click the green `⬆ v3.45.0` UpdateChip and assert `POST /api/update`
   *    fires once and the `rk-jobs:update is running` toast appears.
   * 3. Assert the chip transitions to an enabled `updating…` button with
   *    accessible name `Updating… — click to watch rk-jobs:update`.
   * 4. Click the `updating…` chip and assert the URL navigates to `/workspace`
   *    with no second `POST /api/update` call.
   */
  test("desktop updating… chip links to /workspace", async ({ page }) => {
    const mock = await setupUpdateWatchMock(page);
    await page.goto("/");

    const chip = page.getByRole("button", { name: "Update HexoKit: v3.44.0 → v3.45.0" });
    await expect(chip).toBeVisible();
    await chip.click();

    await expect(page.getByText("rk-jobs:update is running")).toBeVisible();
    expect(mock.posts).toHaveLength(1);

    const watchChip = page.getByRole("button", {
      name: "Updating… — click to watch rk-jobs:update",
    });
    await expect(watchChip).toBeVisible();
    await expect(watchChip).toBeEnabled();
    await expect(watchChip).toContainText("updating…");

    await watchChip.click();
    await expect(page).toHaveURL(/\/workspace$/);
    expect(mock.posts).toHaveLength(1);
  });

  /**
   * Proves: triggering `HexoKit: Update Now` from the command palette with no
   * ambient update chip still lights the shared `updating…` chip in the top bar
   * and clicking it navigates to `/workspace`.
   *
   * Steps:
   * 1. Install the mocked state with no `update-available` payload and navigate
   *    to `/`.
   * 2. Open the command palette, filter to `HexoKit: Update Now`, and select it.
   * 3. Assert `POST /api/update` fires once with `{ force: true }` and the
   *    enabled `updating…` chip appears in the top bar.
   * 4. Click the `updating…` chip and assert navigation to `/workspace`.
   */
  test("palette Update Now surfaces shared clickable updating… chip", async ({ page }) => {
    const mock = await setupUpdateWatchMock(page, { withAmbientUpdate: false });
    await page.goto("/");
    await expect(page.getByRole("button", { name: "More controls" })).toBeVisible();

    const input = await openCommandPalette(page);
    await input.fill("HexoKit: Update Now");
    await page.getByRole("option", { name: /HexoKit: Update Now/ }).click();

    await expect.poll(() => mock.posts.length).toBe(1);
    expect(mock.posts[0]).toEqual({ force: true });

    const watchChip = page.getByRole("button", {
      name: "Updating… — click to watch rk-jobs:update",
    });
    await expect(watchChip).toBeVisible();
    await expect(watchChip).toBeEnabled();

    await watchChip.click();
    await expect(page).toHaveURL(/\/workspace$/);
    expect(mock.posts).toHaveLength(1);
  });

  /**
   * Proves: on a narrow mobile viewport where UpdateChip overflows into the
   * overflow menu (`⋮`), the overflow menu's version row transitions to an
   * enabled `updating…` menuitem that navigates to `/workspace` and closes
   * the menu on click.
   *
   * Steps:
   * 1. Resize to mobile (375×812), install the mocked state, and navigate to `/`.
   * 2. Open the overflow menu (`More controls`) and click the update version
   *    row to trigger `POST /api/update`.
   * 3. Reopen the overflow menu, assert the `updating…` menuitem is enabled
   *    with accessible name `Updating… — click to watch rk-jobs:update`.
   * 4. Click the `updating…` menuitem and assert navigation to `/workspace`
   *    with no second `POST /api/update` call.
   */
  test("mobile overflow menu updating… row links to /workspace", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 280, height: 812 });
    const mock = await setupUpdateWatchMock(page);
    await page.goto("/");

    await page.getByRole("button", { name: "More controls" }).click();
    const menu = page.getByRole("menu", { name: "More controls" });
    await menu.getByRole("menuitem", { name: "Update HexoKit: v3.44.0 → v3.45.0" }).click();

    await expect(page.getByText("rk-jobs:update is running")).toBeVisible();
    expect(mock.posts).toHaveLength(1);

    await page.getByRole("button", { name: "More controls" }).click();
    const reopenedMenu = page.getByRole("menu", { name: "More controls" });
    const watchRow = reopenedMenu.getByRole("menuitem", {
      name: "Updating… — click to watch rk-jobs:update",
    });
    await expect(watchRow).toBeVisible();
    await expect(watchRow).toBeEnabled();

    await watchRow.click();
    await expect(page).toHaveURL(/\/workspace$/);
    await expect(reopenedMenu).toBeHidden();
    expect(mock.posts).toHaveLength(1);
  });
});
