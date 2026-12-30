/**
 * E2E tests for the sidebar `PLANS` A+C filter system (preset bar, Filter
 * Popover, extra-filter chips, default `Mine` Lead-only semantics, strict filter
 * obedience on bound plans, `localStorage` persistence, flyout `lead`/`host`
 * facts) and tokenized `LinkPlanDialog` search + quick filters across desktop
 * (1280x800) and mobile (375x812).
 *
 * Shared setup:
 * - `mockPlanFiltersRig` installs deterministic route stubs for `/api/servers`,
 *   `/api/sessions*`, `/api/linear/auth/status`, `/api/plans`,
 *   `/api/plans/discover`, `/api/windows/*\/select*`, `/ws/terminals`, and the
 *   mock `/ws/state` socket, returning 4 plans across 2 leads (`Sahil` with
 *   `is_me: true`, `Priya` with `is_me: false`), 2 hosts (`aws-01` local,
 *   `aws-02` peer), and 2 orgs (`shllai`, `acme`), plus a discover catalog entry
 *   `"Grid · Discussion backlog"`.
 * - Each `test.describe` sets desktop or mobile viewport and seeds
 *   `hexokit-sidebar-open` in `localStorage` via `page.addInitScript`.
 */
import { expect, test, type Page } from "@playwright/test";
import type { PlanDiscoverRow, PlanRow } from "../../src/api/client";
import { mockStateSocket } from "./_state-socket-mock";

const SERVER = "work";

async function mockPlanFiltersRig(page: Page) {
  const planRows: PlanRow[] = [
    {
      slug_id: "me-aws1",
      org_slug: "shllai",
      org_name: "shll.ai",
      workspaces: [SERVER],
      name: "My AWS1 Plan",
      url: "https://linear.app/shllai/project/me-aws1",
      owner_host: "aws-01",
      lead: {
        id: "u-me",
        name: "Sahil",
        display_name: "sahil",
        email: "sahil@shll.ai",
        is_me: true,
      },
      counts: {
        needs_you: 2,
        ai_ready: 1,
        running: 0,
        in_review: 0,
        waiting_capacity: 0,
        blocked: 0,
        backlog: 0,
        done: 1,
      },
      hitl_quiescent: false,
      plan_complete: false,
    },
    {
      slug_id: "me-aws2",
      org_slug: "acme",
      org_name: "Acme Corp",
      workspaces: [],
      name: "My AWS2 Plan",
      url: "https://linear.app/acme/project/me-aws2",
      owner_host: "aws-02",
      lead: {
        id: "u-me",
        name: "Sahil",
        display_name: "sahil",
        email: "sahil@shll.ai",
        is_me: true,
      },
      counts: {
        needs_you: 0,
        ai_ready: 1,
        running: 0,
        in_review: 0,
        waiting_capacity: 0,
        blocked: 0,
        backlog: 0,
        done: 0,
      },
      hitl_quiescent: false,
      plan_complete: false,
    },
    {
      slug_id: "priya-bound",
      org_slug: "shllai",
      org_name: "shll.ai",
      workspaces: ["sandbox"],
      name: "Priya Bound Plan",
      url: "https://linear.app/shllai/project/priya-bound",
      owner_host: "aws-02",
      lead: {
        id: "u-priya",
        name: "Priya",
        display_name: "priya",
        email: "priya@shll.ai",
        is_me: false,
      },
      counts: {
        needs_you: 1,
        ai_ready: 0,
        running: 0,
        in_review: 0,
        waiting_capacity: 0,
        blocked: 0,
        backlog: 0,
        done: 2,
      },
      hitl_quiescent: false,
      plan_complete: false,
    },
    {
      slug_id: "unassigned-plan",
      org_slug: "acme",
      org_name: "Acme Corp",
      workspaces: [],
      name: "Unassigned Backlog",
      url: "https://linear.app/acme/project/unassigned-plan",
      counts: {
        needs_you: 0,
        ai_ready: 0,
        running: 0,
        in_review: 0,
        waiting_capacity: 0,
        blocked: 0,
        backlog: 2,
        done: 0,
      },
      hitl_quiescent: false,
      plan_complete: false,
    },
  ];

  const discoverRows: PlanDiscoverRow[] = [
    {
      slug_id: "51817d4c0aaf",
      name: "Grid · Discussion backlog",
      state: "started",
      url: "https://linear.app/shllai/project/grid-discussion-51817d4c0aaf",
      org_slug: "shllai",
      org_name: "shll.ai",
      lead: {
        id: "u-me",
        name: "Sahil",
        display_name: "sahil",
        email: "sahil@shll.ai",
        is_me: true,
      },
      updated_at: "2026-12-30T12:00:00Z",
      linked: false,
    },
    {
      slug_id: "777788889999",
      name: "Teammate Roadmap",
      state: "planned",
      url: "https://linear.app/acme/project/roadmap-777788889999",
      org_slug: "acme",
      org_name: "Acme Corp",
      lead: {
        id: "u-priya",
        name: "Priya",
        display_name: "priya",
        email: "priya@shll.ai",
        is_me: false,
      },
      updated_at: "2026-12-30T11:00:00Z",
      linked: false,
    },
  ];

  const sessionsPayload = JSON.stringify([
    {
      name: "dev",
      windows: [
        {
          windowId: "@1",
          index: 0,
          name: "main",
          worktreePath: "/tmp/plan",
          activity: "idle",
          isActiveWindow: true,
          activityTimestamp: 0,
        },
      ],
    },
  ]);

  await mockStateSocket(page, {
    sessionsByServer: { [SERVER]: sessionsPayload },
  });
  await page.routeWebSocket(/\/ws\/terminals/, () => {});
  await page.route("**/api/windows/*/select*", (route) => route.fulfill({ json: { ok: true } }));
  await page.route("**/api/servers", (route) =>
    route.fulfill({
      json: [
        { name: SERVER, sessionCount: 1 },
        { name: "sandbox", sessionCount: 1 },
      ],
    }),
  );
  await page.route("**/api/linear/auth/status", (route) =>
    route.fulfill({
      json: {
        configured: true,
        env_override: false,
        oauth_client_id_configured: false,
        accounts: [
          { org_slug: "shllai", org_name: "shll.ai", auth_kind: "api_key", source: "accounts", removable: true },
          { org_slug: "acme", org_name: "Acme Corp", auth_kind: "api_key", source: "accounts", removable: true },
        ],
      },
    }),
  );
  await page.route(/\/api\/plans(\?.*)?$/, (route) =>
    route.fulfill({
      json: {
        configured: true,
        local_host: "aws-01",
        known_hosts: ["aws-01", "aws-02"],
        plans: planRows,
      },
    }),
  );
  await page.route(/\/api\/plans\/discover(\?.*)?$/, (route) =>
    route.fulfill({
      json: {
        configured: true,
        projects: discoverRows,
      },
    }),
  );
}

test.describe("Plans A+C filter system & tokenized Link Plan — Desktop (1280x800)", () => {
  test.use({ viewport: { width: 1280, height: 800 } });

  test.beforeEach(async ({ page }) => {
    await page.addInitScript(() => {
      window.localStorage.setItem("hexokit-sidebar-open", "true");
    });
  });

  /**
   * Proves: first visit defaults to `Mine` (`leads: ["$me"]`), strictly hides
   * locally bound plans led by teammates, renders `shown/total` counts,
   * supports composing preset bar + `▽` popover multi-select + removable chips,
   * persists explicit `All` across reload, and displays `lead`/`host` in flyout
   * facts.
   *
   * Steps:
   * 1. Open `/${SERVER}` with no saved plan filters and verify `Mine` is
   *    pressed, count reads `2/4`, `My AWS1 Plan` + `My AWS2 Plan` render, and
   *    `Priya Bound Plan` (locally bound) is hidden.
   * 2. Hover `My AWS1 Plan` and assert the flyout facts show `lead: Sahil` and
   *    `host: aws-01`.
   * 3. Click `aws-01` in the preset bar to compose `Mine` + `This host`,
   *    narrowing to `1/4` (`My AWS1 Plan`).
   * 4. Click `▽` (`sidebar-plans-filter-btn`), check `Priya`, verify the
   *    indicator dot, `Priya ×` chip, and `2/4` count (`My AWS1 Plan` + `Priya`
   *    still filtered by `aws-01` host; uncheck `aws-01` to see `3/4`).
   * 5. Remove `Priya ×` chip, then click `All` (`sidebar-plans-preset-all`),
   *    reload the page, and verify `All` persists (`4` total plans shown).
   */
  test("defaults to Mine, obeys active filters on bound plans, composes popover & chips, and persists All", async ({
    page,
  }) => {
    test.setTimeout(30_000);
    await mockPlanFiltersRig(page);
    await page.goto(`/${SERVER}`);

    const sidebar = page.locator("nav[aria-label='Groups']");
    await expect(sidebar.getByTestId("sidebar-plans-count")).toHaveText("2/4", {
      timeout: 10_000,
    });
    await expect(sidebar.getByTestId("sidebar-plans-preset-mine")).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    await expect(sidebar.getByTestId("sidebar-plan-item-me-aws1")).toBeVisible();
    await expect(sidebar.getByTestId("sidebar-plan-item-me-aws2")).toBeVisible();
    await expect(sidebar.getByTestId("sidebar-plan-item-priya-bound")).toHaveCount(0);

    // Flyout facts include lead and host.
    await sidebar.getByTestId("sidebar-plan-item-me-aws1").hover();
    await expect(page.getByTestId("plan-flyout-facts")).toContainText("lead: Sahil");
    await expect(page.getByTestId("plan-flyout-facts")).toContainText("host: aws-01");

    // Compose Mine + This host (aws-01).
    await sidebar.getByTestId("sidebar-plans-preset-host").click();
    await expect(sidebar.getByTestId("sidebar-plans-count")).toHaveText("1/4");
    await expect(sidebar.getByTestId("sidebar-plan-item-me-aws2")).toHaveCount(0);

    // Open Filter Popover, uncheck This host, and check Priya.
    await sidebar.getByTestId("sidebar-plans-filter-btn").click();
    const popover = page.getByTestId("plan-filter-popover");
    await expect(popover).toBeVisible();
    await popover.getByTestId("plan-filter-host-$self").click();
    await popover.getByTestId("plan-filter-lead-u-priya").click();

    await expect(sidebar.getByTestId("sidebar-plans-filter-dot")).toBeVisible();
    await expect(sidebar.getByTestId("sidebar-plans-chip-lead:u-priya")).toBeVisible();
    await expect(sidebar.getByTestId("sidebar-plans-count")).toHaveText("3/4");
    await expect(sidebar.getByTestId("sidebar-plan-item-priya-bound")).toBeVisible();

    // Remove Priya chip via × button.
    await page.keyboard.press("Escape");
    await sidebar.getByLabel("Remove filter Priya").click();
    await expect(sidebar.getByTestId("sidebar-plans-active-chips")).toHaveCount(0);
    await expect(sidebar.getByTestId("sidebar-plans-count")).toHaveText("2/4");

    // Click All and reload: All persists across reload.
    await sidebar.getByTestId("sidebar-plans-preset-all").click();
    await expect(sidebar.getByTestId("sidebar-plans-count")).toHaveText("4");
    await page.reload();
    await expect(sidebar.getByTestId("sidebar-plans-count")).toHaveText("4", {
      timeout: 10_000,
    });
    await expect(sidebar.getByTestId("sidebar-plans-preset-all")).toHaveAttribute(
      "aria-pressed",
      "true",
    );
  });

  /**
   * Proves: `LinkPlanDialog` uses whitespace-tokenized AND search (matching
   * `"Grid · Discussion backlog"` when typing `"grid discussion"`), renders
   * `Mine` + org quick-filter chips, and displays `lead:` subtitles.
   *
   * Steps:
   * 1. Open `/${SERVER}` and click `+` (`sidebar-plans-link-btn`).
   * 2. Verify `lead: Sahil` and `lead: Priya` subtitles render on rows.
   * 3. Type `"grid discussion"` in `link-plan-search-input` and assert
   *    `"Grid · Discussion backlog"` remains visible while `"Teammate Roadmap"`
   *    is filtered out.
   * 4. Clear search, click the `Mine` quick-filter chip (`link-plan-filter-mine`),
   *    and verify only Sahil's project remains; toggle `acme` org chip to narrow
   *    to `Teammate Roadmap`.
   */
  test("LinkPlanDialog matches tokenized 'grid discussion' and supports Mine/org quick chips", async ({
    page,
  }) => {
    test.setTimeout(30_000);
    await mockPlanFiltersRig(page);
    await page.goto(`/${SERVER}`);

    const sidebar = page.locator("nav[aria-label='Groups']");
    await sidebar.getByTestId("sidebar-plans-link-btn").click();
    const dialog = page.getByTestId("link-plan-dialog");
    await expect(dialog).toBeVisible();

    await expect(dialog.getByTestId("link-plan-lead-51817d4c0aaf")).toHaveText("lead: Sahil");
    await expect(dialog.getByTestId("link-plan-lead-777788889999")).toHaveText("lead: Priya");

    const input = dialog.getByTestId("link-plan-search-input");
    await input.fill("grid discussion");
    await expect(dialog.getByTestId("link-plan-row-51817d4c0aaf")).toBeVisible();
    await expect(dialog.getByTestId("link-plan-row-777788889999")).toHaveCount(0);

    await input.fill("");
    await dialog.getByTestId("link-plan-filter-mine").click();
    await expect(dialog.getByTestId("link-plan-row-51817d4c0aaf")).toBeVisible();
    await expect(dialog.getByTestId("link-plan-row-777788889999")).toHaveCount(0);

    await dialog.getByTestId("link-plan-filter-mine").click();
    await dialog.getByTestId("link-plan-filter-org-acme").click();
    await expect(dialog.getByTestId("link-plan-row-51817d4c0aaf")).toHaveCount(0);
    await expect(dialog.getByTestId("link-plan-row-777788889999")).toBeVisible();
  });
});

test.describe("Plans A+C filter system — Mobile (375x812)", () => {
  test.use({ viewport: { width: 375, height: 812 }, hasTouch: true });

  test.beforeEach(async ({ page }) => {
    await page.addInitScript(() => {
      window.localStorage.setItem("hexokit-sidebar-open", "false");
    });
  });

  /**
   * Proves: on 375px mobile, the `PLANS` preset bar, `▽` Filter Popover,
   * filtered empty state, and `Show all` reset render inside the navigation
   * drawer without overflowing viewport bounds.
   *
   * Steps:
   * 1. Open `/${SERVER}` and tap `Toggle navigation` to open the drawer.
   * 2. Verify `sidebar-plans-preset-bar` and `2/4` count render cleanly.
   * 3. Tap `▽` (`sidebar-plans-filter-btn`), verify `plan-filter-popover`
   *    bounding box sits completely within `[0, 375]` x `[0, 812]`.
   * 4. Check `Unassigned` host while `Mine` is active to trigger
   *    `sidebar-plans-filtered-empty`, then tap `Show all` to restore all 4 plans.
   */
  test("mobile drawer renders preset bar, viewport-clamped filter popover, and filtered empty reset", async ({
    page,
  }) => {
    test.setTimeout(30_000);
    await mockPlanFiltersRig(page);
    await page.goto(`/${SERVER}`);

    await page.getByRole("button", { name: "Toggle navigation" }).click();
    const drawer = page.locator("nav[aria-label='Groups']");
    await expect(drawer.getByTestId("sidebar-plans-preset-bar")).toBeVisible({
      timeout: 10_000,
    });
    await expect(drawer.getByTestId("sidebar-plans-count")).toHaveText("2/4");

    await drawer.getByTestId("sidebar-plans-filter-btn").click();
    const popover = page.getByTestId("plan-filter-popover");
    await expect(popover).toBeVisible();

    const box = await popover.boundingBox();
    expect(box).not.toBeNull();
    if (box) {
      expect(box.x).toBeGreaterThanOrEqual(0);
      expect(box.x + box.width).toBeLessThanOrEqual(375);
      expect(box.y).toBeGreaterThanOrEqual(0);
      expect(box.y + box.height).toBeLessThanOrEqual(812);
    }

    // Trigger filtered empty state by selecting Unassigned host alongside Mine, then reset via Show all.
    await popover.getByTestId("plan-filter-host-$unassigned").click();
    await page.keyboard.press("Escape");
    await expect(drawer.getByTestId("sidebar-plans-filtered-empty")).toBeVisible();
    await drawer.getByTestId("sidebar-plans-clear-filters").click();
    await expect(drawer.getByTestId("sidebar-plans-count")).toHaveText("4");
  });
});
