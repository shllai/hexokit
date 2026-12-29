import { test, expect } from "@playwright/test";
import type { Page } from "@playwright/test";
import { mockStateSocket } from "./_state-socket-mock";

// Fully mocked host-page spec: `mockBackend(page)` runs before each
// navigation — `GET /api/servers` is fulfilled with two servers (`regular`
// unprotected, `rk-daemon` with 2 sessions) and the state socket is the
// shared protocol mock. The rk-daemon server's sessions carry rk-jobs (one
// window) and NO rk-code-server session, so the
// card proves the running/not-running fork. The version slot carries the
// additive started/port fields (a ~1h-old daemon). No metrics slot is mocked,
// so the card renders against a metrics-less zone (independent of the
// host-metrics stream). /ws/terminals is accepted and held open — the
// terminal route after a View navigation mounts a relay socket.
// `GET /api/daemon/autostart` is always stubbed (default: the daemon reports
// autostart `off`) so no run depends on the rig host's service manager; a test
// passes its own payload to assert another state, or `null` for a 404 (an
// older daemon). The summary matrix runs at the default desktop viewport and
// at 375×812 with touch/mobile emulation.
const STARTED = Math.floor(Date.now() / 1000) - 3600;

const DAEMON_SESSIONS = JSON.stringify([
  {
    name: "rk-jobs",
    windows: [
      {
        windowId: "@7",
        index: 0,
        name: "update-check",
        worktreePath: "/tmp",
        activity: "idle",
        isActiveWindow: true,
        activityTimestamp: 0,
      },
    ],
  },
]);

const REGULAR_SESSIONS = JSON.stringify([{ name: "main", windows: [] }]);

type AutostartStub = { supported: boolean; summary: string; error?: string } | null;

async function mockBackend(
  page: Page,
  autostart: AutostartStub = { supported: true, summary: "off" },
) {
  await page.route("**/api/health", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        status: "ok",
        hostname: "test-host",
        tunnel: 3000,
        os: "linux",
        channel: "grid",
        hexomux: { available: true, version: "hexomuxd version v0.1.3", running: 1 },
        tmux: { available: false, optional: true },
      }),
    }),
  );
  await page.route("**/api/daemon/autostart", (route) =>
    autostart === null
      ? route.fulfill({ status: 404, contentType: "application/json", body: '{"error":"not found"}' })
      : route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify(autostart),
        }),
  );
  await page.routeWebSocket(/\/ws\/terminals/, () => {
    /* accept and hold the socket open; send nothing */
  });

  await page.route("**/api/grid/host", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        store_state: "ok",
        host: {
          schema_version: 1,
          rev: 2,
          updated_at: "2026-12-29T00:00:00Z",
          workspace_order: ["ws_1", "ws_2"],
          workspaces: {},
        },
        workspaces: [
          {
            id: "ws_1",
            slug: "regular",
            name: "regular",
            mux_id: "ws_1",
            store_state: "ok",
            tab_count: 1,
            mux_running: false,
          },
          {
            id: "ws_2",
            slug: "guarded",
            name: "guarded",
            mux_id: "ws_2",
            protected: true,
            store_state: "ok",
            tab_count: 1,
            mux_running: true,
          },
        ],
      }),
    }),
  );

  await page.route("**/api/servers", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify([{ name: "rk-daemon", sessionCount: 2 }]),
    }),
  );

  await mockStateSocket(page, {
    sessionsByServer: {
      "rk-daemon": DAEMON_SESSIONS,
      regular: REGULAR_SESSIONS,
    },
    version: { version: "3.9.1", boot: "b1", brew: false, started: STARTED, port: 3000 },
  });
}

test.describe("HexoKit system card (HOST HEALTH zone)", () => {
  /**
   * Proves: the system card renders inside the Host health zone with the
   * version/uptime/port daemon line, Restart control, primary `hexomuxd`
   * runtime row (with active count + store state), sibling service rows
   * (jobs running, code-server not running) without dead View buttons, and
   * `tmux (optional)` row below; and the shield glyph marks protected Grid
   * workspaces while unprotected ones stay unmarked.
   *
   * Steps:
   * 1. Install the mocked backend, navigate to `/`.
   * 2. Assert the `HexoKit system` card is visible inside the `Host health` region.
   * 3. Assert the daemon line shows `v3.9.1`, an `up 1h…` uptime, and `:3000`.
   * 4. Assert `hexomuxd` primary row shows `v0.1.3 · 1 active · store ok` and
   *    `tmux (optional)` shows `not installed · optional`.
   * 5. Assert the Restart button and service rows (`1 job`, `not running`, no
   *    `remotes`, zero `View` buttons).
   * 6. Assert `shield-guarded` is visible on the Workspaces grid and
   *    `shield-regular` is absent.
   */
  test("renders the daemon line, hexomuxd primary and tmux optional rows, service rows without dead View links, and protected Grid workspace shield", async ({
    page,
  }) => {
    await mockBackend(page);
    await page.goto("/");

    const zone = page.getByRole("region", { name: "Host health" });
    const card = zone.getByLabel("HexoKit system");
    await expect(card).toBeVisible({ timeout: 10_000 });
    await expect(card).toContainText("v3.9.1");
    await expect(card).toContainText("up 1h");
    await expect(card).toContainText(":3000");
    await expect(card.getByRole("button", { name: "Restart" })).toBeVisible();

    await expect(card.getByTestId("system-card-hexomux")).toContainText("hexomuxd");
    await expect(card.getByTestId("system-card-hexomux")).toContainText("v0.1.3 · 1 active · store ok");
    await expect(card.getByTestId("system-card-tmux")).toContainText("tmux (optional)");
    await expect(card.getByTestId("system-card-tmux")).toContainText("not installed · optional");

    await expect(card.getByText("1 job")).toBeVisible();
    await expect(card.getByText("remotes")).toHaveCount(0);
    await expect(card.getByText("not running")).toBeVisible();
    await expect(card.getByRole("button", { name: "View" })).toHaveCount(0);

    const workspaces = page.getByRole("region", { name: "Workspaces" });
    await expect(workspaces.getByTestId("shield-guarded")).toBeVisible();
    await expect(workspaces.getByTestId("shield-regular")).toHaveCount(0);
  });

  /**
   * Proves: the system card shows a read-only `autostart` row between the
   * daemon line and the service rows carrying the daemon's summary verbatim,
   * with no control inside it — turning autostart on stays a CLI act.
   *
   * Steps:
   * 1. Install the mocked backend with the autostart endpoint stubbed to the
   *    login-only summary, navigate to `/`.
   * 2. Assert the `system-card-autostart` row is visible inside the
   *    `HexoKit system` card and reads `autostart` + the full login-only
   *    summary.
   * 3. Assert the row contains no button or link.
   * 4. Assert the Restart button and the service rows are still present.
   */
  test("shows the read-only autostart row with the daemon's summary", async ({ page }) => {
    await mockBackend(page, {
      supported: true,
      summary: "login only (not boot)",
    });
    await page.goto("/");

    const card = page.getByLabel("HexoKit system");
    await expect(card).toBeVisible({ timeout: 10_000 });
    const row = card.getByTestId("system-card-autostart");
    await expect(row).toBeVisible();
    await expect(row).toContainText("autostart");
    await expect(row).toContainText("login only (not boot)");
    await expect(row.locator("button, a")).toHaveCount(0);

    await expect(card.getByRole("button", { name: "Restart" })).toBeVisible();
    await expect(card.getByText("1 job")).toBeVisible();
  });

  /**
   * Proves: every off-prefixed autostart summary carries the CLI remediation,
   * including a registered unit that cannot start at boot because lingering
   * is off; the rest of the summary stays verbatim.
   *
   * Steps:
   * 1. Stub the autostart endpoint with `off (lingering is off)` and open `/`.
   * 2. Assert the row reads that exact reason followed by `xk daemon autostart on`.
   * 3. Assert the row remains read-only.
   */
  test("appends the enable command to an off-prefixed autostart reason", async ({ page }) => {
    await mockBackend(page, {
      supported: true,
      summary: "off (lingering is off)",
    });
    await page.goto("/");

    const row = page.getByTestId("system-card-autostart");
    await expect(row).toBeVisible({ timeout: 10_000 });
    await expect(row).toContainText("off (lingering is off) — xk daemon autostart on");
    await expect(row.locator("button, a")).toHaveCount(0);
  });

  for (const mobile of [false, true]) {
    test.describe(mobile ? "mobile" : "desktop", () => {
      if (mobile) test.use({ viewport: { width: 375, height: 812 }, hasTouch: true, isMobile: true });
      for (const scenario of [
        { summary: "on (boot)", remediation: false },
        { summary: "off (lingering unknown)", remediation: true },
        { summary: "off (registered but disabled)", remediation: true },
      ]) {
        /**
         * Proves: the current boot and off-reason summaries render correctly on
         * this viewport, with the CLI remediation appended to every off state
         * and never to the boot-ready state.
         *
         * Steps:
         * 1. Stub the autostart endpoint with this scenario's summary and open `/`.
         * 2. Assert the row is visible and carries the expected exact text.
         * 3. Assert the row stays read-only.
         */
        test(`${mobile ? "mobile" : "desktop"}: renders ${scenario.summary}`, async ({ page }) => {
          await mockBackend(page, { supported: true, summary: scenario.summary });
          await page.goto("/");

          const row = page.getByTestId("system-card-autostart");
          await expect(row).toBeVisible({ timeout: 10_000 });
          const expected = scenario.remediation
            ? `${scenario.summary} — xk daemon autostart on`
            : scenario.summary;
          await expect(row).toContainText(expected);
          if (!scenario.remediation) await expect(row).not.toContainText("xk daemon autostart on");
          await expect(row.locator("button, a")).toHaveCount(0);
        });
      }
    });
  }

  /**
   * Proves: an older daemon that 404s the autostart route leaves the card
   * intact — the autostart row is simply absent.
   *
   * Steps:
   * 1. Install the mocked backend with the autostart endpoint answering 404,
   *    navigate to `/`.
   * 2. Assert the card renders its daemon line and service rows.
   * 3. Assert no `system-card-autostart` element exists.
   */
  test("hides the autostart row when the daemon does not serve the route", async ({ page }) => {
    await mockBackend(page, null);
    await page.goto("/");

    const card = page.getByLabel("HexoKit system");
    await expect(card).toBeVisible({ timeout: 10_000 });
    await expect(card).toContainText("v3.9.1");
    await expect(card.getByText("1 job")).toBeVisible();
    await expect(card.getByTestId("system-card-autostart")).toHaveCount(0);
  });
});
