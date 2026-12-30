/**
 * Label-filtered `PLANS` sidebar discovery, `LinkPlanDialog` picker (`+` header
 * button, empty-state `Link plan…`, and `Cmd+K` `Plan: Link Linear project…`),
 * staying on the current route after linking, and unbound flyout `Unlink plan`.
 *
 * Shared setup: each test installs `mockPlanLinkRig` which stubs
 * `/api/servers`, `/api/sessions*`, `/api/linear/auth/status`, `/api/plans`,
 * `/api/plans/discover`, `/api/plans/*\/link`, `/api/plans/*\/unlink`,
 * `/ws/terminals`, and `/ws/state` (`mockStateSocket` + `emitPlans`) so no
 * live Linear API key or tmux session is touched while driving the real SPA on
 * the throwaway rig.
 */
import { expect, test, type Page } from "@playwright/test";
import type { PlanDiscoverRow, PlanRow } from "../../src/api/client";
import { openPalette } from "./_ready";
import { emitPlans, mockStateSocket } from "./_state-socket-mock";

const SERVER = "default";
const BOUND_SLUG = "573761b6c268";
const LINKED_SLUG = "aaaa1111aaaa";
const UNLINKED_SLUG = "bbbb2222bbbb";
const OPS_SLUG = "cccc3333cccc";

type LinkRig = {
  linkedCalls: Array<{ slug: string; account?: string }>;
  unlinkedCalls: Array<{ slug: string; account?: string }>;
};

async function mockPlanLinkRig(
  page: Page,
  opts?: { emptyInitially?: boolean },
): Promise<LinkRig> {
  let gen = 1;
  const rig: LinkRig = { linkedCalls: [], unlinkedCalls: [] };

  const catalog: Array<PlanDiscoverRow & { counts?: PlanRow["counts"] }> = [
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
      linked: !opts?.emptyInitially,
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
      slug_id: OPS_SLUG,
      name: "Company Ops",
      state: "started",
      url: `https://linear.app/shllai/project/ops-${OPS_SLUG}`,
      org_slug: "shllai",
      org_name: "shll.ai",
      updated_at: "2026-12-30T09:00:00Z",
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

    const visible = catalog.filter((p) => {
      if (opts?.emptyInitially && p.slug_id === BOUND_SLUG && !p.linked) {
        return false;
      }
      const isBound = (p.bound_workspaces?.length ?? 0) > 0;
      if (isBound) return true;
      return includeUnbound && p.linked;
    });

    const plans: PlanRow[] = visible.map((p) => ({
      slug_id: p.slug_id,
      org_slug: p.org_slug,
      org_name: p.org_name,
      workspaces: p.bound_workspaces ?? [],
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
    const url = new URL(route.request().url());
    const q = (url.searchParams.get("q") ?? "").trim().toLowerCase();
    const projects = catalog
      .filter((p) => {
        if (!q) return true;
        return (
          p.name.toLowerCase().includes(q) ||
          p.slug_id.toLowerCase().includes(q) ||
          (p.org_slug ?? "").toLowerCase().includes(q)
        );
      })
      .map(({ counts: _c, ...row }) => row);
    return route.fulfill({ json: { configured: true, projects } });
  });

  await page.route("**/api/plans/*/link", async (route) => {
    const slug = new URL(route.request().url()).pathname.split("/").at(-2) ?? "";
    const body = (route.request().postDataJSON() as { account?: string } | null) ?? {};
    rig.linkedCalls.push({ slug, account: body.account });
    const target = catalog.find((p) => p.slug_id === slug);
    const changed = Boolean(target && !target.linked);
    if (target) target.linked = true;
    await route.fulfill({
      json: {
        slug_id: slug,
        name: target?.name ?? slug,
        org_slug: target?.org_slug,
        org_name: target?.org_name,
        label: "plan",
        linked: true,
        changed,
      },
    });
    emitPlans(++gen, [slug]);
  });

  await page.route("**/api/plans/*/unlink", async (route) => {
    const slug = new URL(route.request().url()).pathname.split("/").at(-2) ?? "";
    const body = (route.request().postDataJSON() as { account?: string } | null) ?? {};
    rig.unlinkedCalls.push({ slug, account: body.account });
    const target = catalog.find((p) => p.slug_id === slug);
    const changed = Boolean(target && target.linked);
    if (target) target.linked = false;
    await route.fulfill({
      json: {
        slug_id: slug,
        name: target?.name ?? slug,
        org_slug: target?.org_slug,
        org_name: target?.org_name,
        label: "plan",
        linked: false,
        changed,
      },
    });
    emitPlans(++gen, [slug]);
  });

  return rig;
}

test.describe("Plan label filtering and Link Plan picker — Desktop (1280x800)", () => {
  test.use({ viewport: { width: 1280, height: 800 } });

  test.beforeEach(async ({ page }) => {
    await page.addInitScript(() => {
      window.localStorage.setItem("hexokit-sidebar-open", "true");
    });
  });

  /**
   * Proves: sidebar `PLANS` renders bound plans plus only `plan`-labeled
   * unbound projects, clicking `+` opens `LinkPlanDialog` without collapsing
   * the panel, linking adds the project in place without navigating away, and
   * unbound flyout `Unlink plan` removes the project from `PLANS`.
   *
   * Steps:
   * 1. Open `/${SERVER}` and verify `Plan to Plan` and `Linked Alpha` render
   *    under `PLANS` while unlabeled `Unlinked Beta` and `Company Ops` do not.
   * 2. Click `+` (`sidebar-plans-link-btn`) and assert `PLANS` remains expanded
   *    while `link-plan-dialog` opens with multi-org badges and `Linked ✓` on
   *    `Linked Alpha`.
   * 3. Filter for `"Beta"` in `link-plan-search-input` and click
   *    `link-plan-row-${UNLINKED_SLUG}` to link `Unlinked Beta`.
   * 4. Assert `POST /api/plans/${UNLINKED_SLUG}/link` fires, the row updates
   *    to `Linked ✓`, a toast confirms linking, URL stays on `/${SERVER}`, and
   *    `Unlinked Beta` appears in sidebar `PLANS`.
   * 5. Close the dialog with `Escape`, hover `Unlinked Beta` to open its flyout
   *    card, click `Unlink plan`, and assert `Unlinked Beta` leaves `PLANS`.
   */
  test("filters sidebar PLANS by label, links via + picker without navigating, and unlinks from flyout", async ({
    page,
  }) => {
    const rig = await mockPlanLinkRig(page);
    await page.goto(`/${SERVER}`);

    const sidebar = page.locator("nav[aria-label='Groups']");
    await expect(sidebar.getByTestId(`sidebar-plan-item-${BOUND_SLUG}`)).toBeVisible({
      timeout: 10_000,
    });
    await expect(sidebar.getByTestId(`sidebar-plan-item-${LINKED_SLUG}`)).toBeVisible();
    await expect(sidebar.getByTestId(`sidebar-plan-item-${UNLINKED_SLUG}`)).toHaveCount(0);
    await expect(sidebar.getByTestId(`sidebar-plan-item-${OPS_SLUG}`)).toHaveCount(0);

    await sidebar.getByTestId("sidebar-plans-link-btn").click();
    await expect(sidebar.getByTestId(`sidebar-plan-item-${BOUND_SLUG}`)).toBeVisible();

    const dialog = page.getByTestId("link-plan-dialog");
    await expect(dialog).toBeVisible();
    await expect(dialog.getByTestId(`link-plan-linked-${LINKED_SLUG}`)).toHaveText("Linked ✓");
    await expect(dialog.getByTestId(`link-plan-org-${UNLINKED_SLUG}`)).toHaveText("acme");

    const search = dialog.getByTestId("link-plan-search-input");
    await search.fill("Beta");
    await expect(dialog.getByTestId(`link-plan-row-${OPS_SLUG}`)).toHaveCount(0);
    await dialog.getByTestId(`link-plan-row-${UNLINKED_SLUG}`).click();

    await expect(dialog.getByTestId(`link-plan-linked-${UNLINKED_SLUG}`)).toHaveText("Linked ✓");
    await expect(page.getByText("Linked Unlinked Beta")).toBeVisible();
    expect(rig.linkedCalls).toEqual([{ slug: UNLINKED_SLUG, account: "acme" }]);
    await expect(page).toHaveURL(new RegExp(`/${SERVER}$`));

    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();

    const betaRow = sidebar.getByTestId(`sidebar-plan-item-${UNLINKED_SLUG}`);
    await expect(betaRow).toBeVisible();
    await betaRow.hover();

    const unlinkBtn = page.getByTestId("plan-flyout-unlink-action");
    await expect(unlinkBtn).toBeVisible();
    await unlinkBtn.click();

    await expect(page.getByText("Unlinked Unlinked Beta")).toBeVisible();
    expect(rig.unlinkedCalls).toEqual([{ slug: UNLINKED_SLUG, account: "acme" }]);
    await expect(sidebar.getByTestId(`sidebar-plan-item-${UNLINKED_SLUG}`)).toHaveCount(0);
  });

  /**
   * Proves: when zero plans are linked, `PLANS` shows the `No linked plans`
   * empty state with `Link plan…`, and `Cmd+K` (`Plan: Link Linear project…`)
   * opens the shared `LinkPlanDialog` picker.
   *
   * Steps:
   * 1. Mock zero initial linked plans and open `/${SERVER}`.
   * 2. Verify `sidebar-plans-empty` renders `No linked plans` and the
   *    `sidebar-plans-empty-link-btn` (`Link plan…`) button.
   * 3. Open the command palette (`openPalette`), search `"Link Linear"`, and
   *    select `Plan: Link Linear project…`.
   * 4. Verify `link-plan-dialog` opens, link `Unlinked Beta`, press `Escape`,
   *    and confirm `Unlinked Beta` replaces the empty state in `PLANS`.
   */
  test("opens LinkPlanDialog from Cmd+K alongside the No linked plans empty state", async ({
    page,
  }) => {
    await mockPlanLinkRig(page, { emptyInitially: true });
    await page.goto(`/${SERVER}`);

    const sidebar = page.locator("nav[aria-label='Groups']");
    await expect(sidebar.getByTestId("sidebar-plans-empty")).toBeVisible({ timeout: 10_000 });
    await expect(sidebar.getByTestId("sidebar-plans-empty")).toContainText("No linked plans");
    await expect(sidebar.getByTestId("sidebar-plans-empty-link-btn")).toBeVisible();

    const paletteInput = await openPalette(page);
    await paletteInput.fill("Link Linear");
    const entry = page.getByRole("option", { name: /Plan: Link Linear project/ });
    await expect(entry).toBeVisible();
    await entry.click();

    const dialog = page.getByTestId("link-plan-dialog");
    await expect(dialog).toBeVisible();
    await dialog.getByTestId(`link-plan-row-${UNLINKED_SLUG}`).click();
    await expect(dialog.getByTestId(`link-plan-linked-${UNLINKED_SLUG}`)).toBeVisible();

    await page.keyboard.press("Escape");
    await expect(sidebar.getByTestId(`sidebar-plan-item-${UNLINKED_SLUG}`)).toBeVisible();
  });
});

test.describe("Plan Link picker — Mobile (375x812)", () => {
  test.use({ viewport: { width: 375, height: 812 } });

  /**
   * Proves: on a 375px mobile viewport, opening the navigation drawer exposes
   * the `PLANS` `+` link button without horizontal overflow and opens
   * `LinkPlanDialog` within viewport bounds.
   *
   * Steps:
   * 1. Open `/${SERVER}` at `375x812` and open the mobile navigation drawer.
   * 2. Verify `sidebar-plans-link-btn` is visible inside the drawer and click
   *    it.
   * 3. Verify `link-plan-dialog` fits completely inside the 375px viewport
   *    (`box.x >= 0` and `box.x + box.width <= 375`).
   * 4. Link `Unlinked Beta`, close the dialog, reopen the drawer if needed,
   *    and verify `Unlinked Beta` renders under `PLANS`.
   */
  test("opens LinkPlanDialog from mobile drawer + button within 375px bounds", async ({
    page,
  }) => {
    await mockPlanLinkRig(page);
    await page.goto(`/${SERVER}`);

    await page.getByRole("button", { name: "Toggle navigation" }).click();
    const sidebar = page.locator("nav[aria-label='Groups']");
    const linkBtn = sidebar.getByTestId("sidebar-plans-link-btn");
    await expect(linkBtn).toBeVisible({ timeout: 10_000 });
    await linkBtn.click();

    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    const box = await dialog.boundingBox();
    expect(box).not.toBeNull();
    expect(box!.x).toBeGreaterThanOrEqual(0);
    expect(box!.x + box!.width).toBeLessThanOrEqual(375);

    await dialog.getByTestId(`link-plan-row-${UNLINKED_SLUG}`).click();
    await expect(dialog.getByTestId(`link-plan-linked-${UNLINKED_SLUG}`)).toBeVisible();
    await page.keyboard.press("Escape");

    await page.getByRole("button", { name: "Toggle navigation" }).click();
    await expect(sidebar.getByTestId(`sidebar-plan-item-${UNLINKED_SLUG}`)).toBeVisible();
  });
});
