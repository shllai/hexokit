/**
 * Demo: label-filtered `PLANS` sidebar, `+` `LinkPlanDialog` picker (staying
 * on current route), and unbound flyout `Unlink plan` action across desktop
 * (1280x800) and mobile (375x812).
 *
 * Shared setup: self-contained route stubs for `/api/servers`, `/api/plans`,
 * `/api/plans/discover`, `/api/plans/*\/link`, `/api/plans/*\/unlink`,
 * `/api/linear/auth/status`, `/ws/terminals`, and `/ws/state` so no live
 * Linear API key or tmux server is required.
 */
import { expect, test, beat } from "./_demo";
import { emitPlans, mockStateSocket } from "../e2e/_state-socket-mock";

const SERVER = "default";
const BOUND_SLUG = "573761b6c268";
const LINKED_SLUG = "aaaa1111aaaa";
const UNLINKED_SLUG = "bbbb2222bbbb";

/**
 * Proves: sidebar `PLANS` hides unlabeled Linear projects by default, `+`
 * opens `LinkPlanDialog` to attach the `plan` label without navigating away,
 * and hovering an unbound plan exposes `Unlink plan`.
 *
 * Steps:
 * 1. Stub 1 bound plan, 1 `plan`-labeled unbound plan, and 2 unlabeled Linear
 *    projects (`Unlinked Beta` and `Company Ops`).
 * 2. On desktop (1280x800): open `/${SERVER}`, click `+` in `PLANS`, filter for
 *    `"Beta"`, click `Unlinked Beta` to link it, close the dialog, hover
 *    `Unlinked Beta`, and click `Unlink plan`.
 * 3. On mobile (375x812): open the navigation drawer, tap `+` in `PLANS`,
 *    link `Unlinked Beta`, close the dialog, and reopen the drawer to show it
 *    listed under `PLANS`.
 */
test("label-filtered PLANS sidebar, LinkPlanDialog picker, and flyout Unlink plan", async ({
  page,
}, testInfo) => {
  const mobile = testInfo.project.name.includes("mobile");
  let gen = 1;
  const catalog = [
    {
      slug_id: BOUND_SLUG,
      name: "Plan to Plan",
      state: "started",
      url: `https://linear.app/shllai/project/p-${BOUND_SLUG}`,
      org_slug: "shllai",
      org_name: "shll.ai",
      updated_at: "2026-12-30T12:00:00Z",
      linked: false,
      bound_workspaces: [SERVER],
      counts: {
        needs_you: 1,
        ai_ready: 1,
        running: 0,
        in_review: 0,
        waiting_capacity: 0,
        blocked: 0,
        backlog: 0,
        done: 2,
      },
    },
    {
      slug_id: LINKED_SLUG,
      name: "Linked Alpha",
      state: "started",
      url: `https://linear.app/shllai/project/alpha-${LINKED_SLUG}`,
      org_slug: "shllai",
      org_name: "shll.ai",
      updated_at: "2026-12-30T11:00:00Z",
      linked: true,
      bound_workspaces: [] as string[],
      counts: {
        needs_you: 0,
        ai_ready: 1,
        running: 0,
        in_review: 0,
        waiting_capacity: 0,
        blocked: 0,
        backlog: 0,
        done: 1,
      },
    },
    {
      slug_id: UNLINKED_SLUG,
      name: "Unlinked Beta",
      state: "planned",
      url: `https://linear.app/acme/project/beta-${UNLINKED_SLUG}`,
      org_slug: "acme",
      org_name: "Acme Corp",
      updated_at: "2026-12-30T10:00:00Z",
      linked: false,
      bound_workspaces: [] as string[],
      counts: {
        needs_you: 0,
        ai_ready: 2,
        running: 0,
        in_review: 0,
        waiting_capacity: 0,
        blocked: 0,
        backlog: 0,
        done: 0,
      },
    },
    {
      slug_id: "cccc3333cccc",
      name: "Company Ops",
      state: "started",
      url: "https://linear.app/shllai/project/ops-cccc3333cccc",
      org_slug: "shllai",
      org_name: "shll.ai",
      updated_at: "2026-12-30T09:00:00Z",
      linked: false,
      bound_workspaces: [] as string[],
      counts: undefined,
    },
  ];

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
    route.fulfill({ json: [{ name: SERVER, sessionCount: 1 }] }),
  );
  await page.route("**/api/linear/auth/status", (route) =>
    route.fulfill({
      json: {
        configured: true,
        oauth_client_id_configured: false,
        accounts: [
          { org_slug: "shllai", org_name: "shll.ai", auth_kind: "api_key", source: "accounts", removable: true },
          { org_slug: "acme", org_name: "Acme Corp", auth_kind: "api_key", source: "accounts", removable: true },
        ],
      },
    }),
  );
  await page.route(/\/api\/plans(\?.*)?$/, (route) => {
    const url = new URL(route.request().url());
    const inc = url.searchParams.get("include_unbound");
    const includeUnbound = inc === "1" || inc?.toLowerCase() === "true";
    const plans = catalog
      .filter((p) => p.bound_workspaces.length > 0 || (includeUnbound && p.linked))
      .map((p) => ({
        slug_id: p.slug_id,
        org_slug: p.org_slug,
        org_name: p.org_name,
        workspaces: p.bound_workspaces,
        name: p.name,
        url: p.url,
        lead: {
          id: "u-me",
          name: "Sahil",
          display_name: "sahil",
          email: "sahil@shll.ai",
          is_me: true,
        },
        counts: p.counts,
        hitl_quiescent: false,
        plan_complete: false,
      }));
    return route.fulfill({ json: { configured: true, plans } });
  });
  await page.route(/\/api\/plans\/discover(\?.*)?$/, (route) => {
    const projects = catalog.map(({ counts: _c, ...rest }) => rest);
    return route.fulfill({ json: { configured: true, projects } });
  });
  await page.route("**/api/plans/*/link", async (route) => {
    const slug = new URL(route.request().url()).pathname.split("/").at(-2) ?? "";
    const target = catalog.find((p) => p.slug_id === slug);
    if (target) target.linked = true;
    await route.fulfill({
      json: {
        slug_id: slug,
        name: target?.name ?? slug,
        org_slug: target?.org_slug,
        label: "plan",
        linked: true,
        changed: true,
      },
    });
    emitPlans(++gen, [slug]);
  });
  await page.route("**/api/plans/*/unlink", async (route) => {
    const slug = new URL(route.request().url()).pathname.split("/").at(-2) ?? "";
    const target = catalog.find((p) => p.slug_id === slug);
    if (target) target.linked = false;
    await route.fulfill({
      json: {
        slug_id: slug,
        name: target?.name ?? slug,
        org_slug: target?.org_slug,
        label: "plan",
        linked: false,
        changed: true,
      },
    });
    emitPlans(++gen, [slug]);
  });

  await page.goto(`/${SERVER}`);
  const sidebar = page.locator("nav[aria-label='Groups']");

  if (mobile) {
    await page.getByRole("button", { name: "Toggle navigation" }).click();
  }
  await expect(sidebar.getByTestId(`sidebar-plan-item-${BOUND_SLUG}`)).toBeVisible({
    timeout: 15_000,
  });
  await beat(page, 1_400);

  await sidebar.getByTestId("sidebar-plans-link-btn").click();
  const dialog = page.getByTestId("link-plan-dialog");
  await expect(dialog).toBeVisible();
  await beat(page, 1_200);

  await dialog.getByTestId("link-plan-search-input").fill("Beta");
  await beat(page, 800);
  await dialog.getByTestId(`link-plan-row-${UNLINKED_SLUG}`).click();
  await expect(dialog.getByTestId(`link-plan-linked-${UNLINKED_SLUG}`)).toBeVisible();
  await beat(page, 1_200);

  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();

  if (mobile) {
    await page.getByRole("button", { name: "Toggle navigation" }).click();
    await expect(sidebar.getByTestId(`sidebar-plan-item-${UNLINKED_SLUG}`)).toBeVisible();
    await beat(page, 1_400);
    return;
  }

  const betaRow = sidebar.getByTestId(`sidebar-plan-item-${UNLINKED_SLUG}`);
  await expect(betaRow).toBeVisible();
  await betaRow.hover();
  await beat(page, 1_200);
  await page.getByTestId("plan-flyout-unlink-action").click();
  await expect(sidebar.getByTestId(`sidebar-plan-item-${UNLINKED_SLUG}`)).toHaveCount(0);
  await beat(page, 1_400);
});
