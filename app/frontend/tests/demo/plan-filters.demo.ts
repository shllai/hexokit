/**
 * Demo: `PLANS` A+C filter system (preset bar `All`/`Mine`/`aws-01`, `▽`
 * Filter Popover, removable extra-filter chips, default `Mine`, strict filter
 * obedience on bound plans) and tokenized `"grid discussion"` search in
 * `LinkPlanDialog` across desktop (1280x800) and mobile (375x812).
 *
 * Shared setup: self-contained route stubs for `/api/servers`, `/api/plans`,
 * `/api/plans/discover`, `/api/linear/auth/status`, `/ws/terminals`, and
 * `/ws/state` so no live Linear API key or tmux server is required.
 */
import { expect, test, beat } from "./_demo";
import { mockStateSocket } from "../e2e/_state-socket-mock";

const SERVER = "work";

/**
 * Proves: sidebar `PLANS` defaults to `Mine`, composes preset bar + `▽`
 * popover + extra-filter chips across desktop and mobile, and `LinkPlanDialog`
 * matches `"grid discussion"` against `"Grid · Discussion backlog"`.
 *
 * Steps:
 * 1. Stub 4 plans across 2 leads (`Sahil` `is_me: true`, `Priya` `is_me: false`),
 *    2 hosts (`aws-01` local, `aws-02` peer), and 2 orgs (`shllai`, `acme`).
 * 2. Show initial `Mine` view (`2/4`), click `aws-01` preset (`1/4`), open `▽`
 *    popover to check `Priya`, show removable `Priya ×` chip, and reset via
 *    `All`.
 * 3. Open `LinkPlanDialog`, type `"grid discussion"`, and show `"Grid ·
 *    Discussion backlog"` matched with `lead: Sahil`.
 */
test("plans A+C filter system and tokenized LinkPlanDialog search", async ({
  page,
}, testInfo) => {
  const mobile = testInfo.project.name.includes("mobile");

  await page.addInitScript((isMob: boolean) => {
    window.localStorage.setItem("hexokit-sidebar-open", isMob ? "false" : "true");
  }, mobile);

  await mockStateSocket(page, {
    sessionsByServer: {
      [SERVER]: JSON.stringify([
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
      ]),
    },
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
        plans: [
          {
            slug_id: "me-aws1",
            org_slug: "shllai",
            org_name: "shll.ai",
            workspaces: [SERVER],
            name: "My AWS1 Plan",
            url: "https://linear.app/shllai/project/me-aws1",
            owner_host: "aws-01",
            lead: { id: "u-me", name: "Sahil", display_name: "sahil", is_me: true },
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
            lead: { id: "u-me", name: "Sahil", display_name: "sahil", is_me: true },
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
            lead: { id: "u-priya", name: "Priya", display_name: "priya", is_me: false },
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
        ],
      },
    }),
  );
  await page.route(/\/api\/plans\/discover(\?.*)?$/, (route) =>
    route.fulfill({
      json: {
        configured: true,
        projects: [
          {
            slug_id: "51817d4c0aaf",
            name: "Grid · Discussion backlog",
            state: "started",
            url: "https://linear.app/shllai/project/grid-51817d4c0aaf",
            org_slug: "shllai",
            org_name: "shll.ai",
            lead: { id: "u-me", name: "Sahil", display_name: "sahil", is_me: true },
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
            lead: { id: "u-priya", name: "Priya", display_name: "priya", is_me: false },
            updated_at: "2026-12-30T11:00:00Z",
            linked: false,
          },
        ],
      },
    }),
  );

  await page.goto(`/${SERVER}`);
  const sidebar = page.locator("nav[aria-label='Groups']");

  if (mobile) {
    await page.getByRole("button", { name: "Toggle navigation" }).click();
  }
  await expect(sidebar.getByTestId("sidebar-plans-count")).toHaveText("2/4", {
    timeout: 15_000,
  });
  await beat(page, 1_200);

  // Compose Mine + aws-01 host preset.
  await sidebar.getByTestId("sidebar-plans-preset-host").click();
  await expect(sidebar.getByTestId("sidebar-plans-count")).toHaveText("1/4");
  await beat(page, 1_000);

  // Open Filter Popover, uncheck This host, check Priya.
  await sidebar.getByTestId("sidebar-plans-filter-btn").click();
  const popover = page.getByTestId("plan-filter-popover");
  await expect(popover).toBeVisible();
  await beat(page, 900);
  await popover.getByTestId("plan-filter-host-$self").click();
  await popover.getByTestId("plan-filter-lead-u-priya").click();
  await expect(sidebar.getByTestId("sidebar-plans-count")).toHaveText("3/4");
  await beat(page, 1_200);

  await page.keyboard.press("Escape");
  await sidebar.getByTestId("sidebar-plans-preset-all").click();
  await expect(sidebar.getByTestId("sidebar-plans-count")).toHaveText("4");
  await beat(page, 1_000);

  // Open LinkPlanDialog and run tokenized search "grid discussion".
  await sidebar.getByTestId("sidebar-plans-link-btn").click();
  const dialog = page.getByTestId("link-plan-dialog");
  await expect(dialog).toBeVisible();
  await beat(page, 900);
  await dialog.getByTestId("link-plan-search-input").fill("grid discussion");
  await expect(dialog.getByTestId("link-plan-row-51817d4c0aaf")).toBeVisible();
  await beat(page, 1_400);
});
