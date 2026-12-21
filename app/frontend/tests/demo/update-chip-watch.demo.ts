/**
 * Before and after use the same mocked workspace (`work`) + `rk-daemon`
 * (`rk-jobs:update` window `@5`) setup with a released Homebrew daemon v3.44.0,
 * a pending update to v3.45.0, and a stubbed `POST /api/update` returning
 * `202` with `watch: { server: "rk-daemon", session: "rk-jobs", window: "update", window_id: "@5" }`.
 * - Before: clicking the update control flips `updating…` to a disabled,
 *   unclickable state (`disabled:cursor-not-allowed`) once the toast fades.
 * - After: `updating…` stays enabled and clickable with tooltip
 *   `Updating… — click to watch rk-jobs:update`, and clicking it navigates
 *   straight to `/rk-daemon/5` (`rk-jobs:update` tab).
 */
import { beat, expect, test } from "./_demo";
import { mockStateSocket } from "../e2e/_state-socket-mock";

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

test("updating… button links to rk-daemon rk-jobs:update tab", async ({ page }, testInfo) => {
  const posts: unknown[] = [];

  await page.routeWebSocket(/\/ws\/terminals/, () => {
    /* accept and hold open; send nothing */
  });
  await page.route("**/api/servers", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify([
        { name: "work", sessionCount: 1 },
        { name: "rk-daemon", sessionCount: 2, protected: true, managed: true },
      ]),
    }),
  );
  await page.route("**/api/update", async (route) => {
    posts.push(route.request().postDataJSON() ?? {});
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
    updateAvailable: MINOR_UPDATE_PAYLOAD,
  });

  await page.goto("/work/1");
  const isMobile = testInfo.project.name === "mobile";

  const chip = page.getByRole("button", { name: "Update HexoKit: v3.44.0 → v3.45.0" });
  if (isMobile && !(await chip.isVisible().catch(() => false))) {
    await page.getByRole("button", { name: "More controls" }).click();
    const menu = page.getByRole("menu", { name: "More controls" });
    const row = menu.getByRole("menuitem", { name: "Update HexoKit: v3.44.0 → v3.45.0" });
    await expect(row).toBeVisible();
    await beat(page, 1000);
    await row.click();
  } else {
    await expect(chip).toBeVisible();
    await beat(page, 1000);
    await chip.click();
  }

  await expect.poll(() => posts.length).toBe(1);
  await expect(page.getByText("rk-jobs:update is running")).toBeVisible();
  await beat(page, 1200);

  if (process.env.DEMO_VARIANT === "before") {
    if (isMobile && !(await chip.isVisible().catch(() => false))) {
      await page.getByRole("button", { name: "More controls" }).click();
      const menu = page.getByRole("menu", { name: "More controls" });
      // Before: reopening the menu loses local updating state or shows disabled updating….
      await expect(menu).toBeVisible();
      await beat(page, 1600);
    } else {
      const disabledChip = page.getByRole("button", { name: "Updating HexoKit" });
      await expect(disabledChip).toBeDisabled();
      await disabledChip.hover({ force: true });
      await beat(page, 1600);
    }
    return;
  }

  if (isMobile) {
    await page.getByRole("button", { name: "More controls" }).click();
    const menu = page.getByRole("menu", { name: "More controls" });
    const watchRow = menu.getByRole("menuitem", {
      name: "Updating… — click to watch rk-jobs:update",
    });
    await expect(watchRow).toBeVisible();
    await expect(watchRow).toBeEnabled();
    await beat(page, 1200);
    await watchRow.click();
  } else {
    const watchChip = page.getByRole("button", {
      name: "Updating… — click to watch rk-jobs:update",
    });
    await expect(watchChip).toBeVisible();
    await expect(watchChip).toBeEnabled();
    await watchChip.hover();
    await beat(page, 1200);
    await watchChip.click();
  }

  await expect(page).toHaveURL(/\/rk-daemon\/5$/);
  expect(posts).toHaveLength(1);
  await beat(page, 1600);
});
