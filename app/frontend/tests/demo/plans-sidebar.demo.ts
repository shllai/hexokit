/**
 * Demo: compact 1-row `PLANS` sidebar section in `GridSidebar` (bound `◈` /
 * unbound `◇`, priority-ordered trailing indicators `{needsYou}` / `done/total`
 * / `✓` / `!`, row-hover flyout card with facts + actions, hover-revealed
 * `Bind ▾` opening a portalled workspace picker), and 375px mobile drawer
 * with always-reachable `Bind ▾`.
 *
 * Runs only under `just demo plans-sidebar` (playwright.demo.config.ts), once
 * per project (desktop 1280x800 and mobile 375x812).
 *
 * Shared setup: mocked by `mockPlanDag` (`../e2e/_plan-dag-mock.ts`) with
 * `extraServers: ["sandbox"]` and two extra plans (one zero-waiting bound
 * plan and one unbound plan) so no live Linear API key or external workspace
 * is touched.
 */
import { expect, test, beat } from "./_demo";
import { mockPlanDag, PLAN_ID, PLAN_SERVER } from "../e2e/_plan-dag-mock";

const READY_TIMEOUT = 30_000;

/**
 * Proves: the single-row `PLANS` sidebar section renders bound (`◈`) and
 * unbound (`◇`) plans with compact trailing indicators, displays a rich
 * right-edge flyout card on desktop hover, binds an unbound plan via the
 * portalled `Bind ▾` popover on both desktop (1280x800) and mobile (375x812),
 * and keeps full-row active highlighting when `/plan/$id` is selected.
 *
 * Steps:
 * 1. Mock bound (`PLAN_ID`, `needs_you: 3`), zero-waiting bound (`Quiet Plan`,
 *    `needs_you: 0`, `2/3`), and unbound (`Multi-Host Sync`, `needs_you: 1`)
 *    plans alongside workspaces `default` and `sandbox`.
 * 2. On desktop: open `/workspace/${PLAN_SERVER}` to show the compact
 *    single-row `PLANS` section in `GridSidebar`, hover `Quiet Plan` to
 *    showcase the right-edge flyout card, hover `Multi-Host Sync` to reveal
 *    `Bind ▾`, open the portalled popover and bind `Multi-Host Sync` to
 *    `sandbox`, and navigate into `/plan/${PLAN_ID}` to show full-row active
 *    highlight.
 * 3. On mobile (375x812): open `/workspace/${PLAN_SERVER}` and the navigation
 *    drawer, showcase the single-row `PLANS` list with always-visible `Bind ▾`,
 *    open the portalled bind popover, and bind `Multi-Host Sync` to `sandbox`
 *    without horizontal overflow.
 */
test("compact single-row PLANS sidebar, row-hover flyout card, and portalled Bind popover", async ({
  page,
}, testInfo) => {
  const mobile = testInfo.project.name.includes("mobile");
  await page.addInitScript((isMob: boolean) => {
    window.localStorage.setItem("hexokit-sidebar-open", isMob ? "false" : "true");
    window.localStorage.setItem("hexokit-panel-sessions-scope", "all");
  }, mobile);
  await mockPlanDag(page, {
    extraServers: ["sandbox"],
    extraPlans: [
      {
        slug_id: "3c8d4e5f6a7b",
        name: "Quiet Plan",
        workspaces: ["sandbox"],
        counts: {
          needs_you: 0,
          ai_ready: 1,
          running: 0,
          in_review: 0,
          waiting_capacity: 0,
          blocked: 0,
          backlog: 0,
          done: 2,
        },
        hitl_quiescent: true,
        plan_complete: false,
      },
      {
        slug_id: "9a4f12e01234",
        name: "Multi-Host Sync",
        workspaces: [],
        counts: {
          needs_you: 1,
          ai_ready: 0,
          running: 0,
          in_review: 0,
          waiting_capacity: 0,
          blocked: 2,
          backlog: 1,
          done: 0,
        },
        hitl_quiescent: true,
        plan_complete: false,
      },
    ],
  });

  if (!mobile) {
    await page.goto(`/workspace/${PLAN_SERVER}`);
    const sidebar = page.getByTestId("grid-sidebar");
    await expect(sidebar.getByTestId(`sidebar-plan-item-${PLAN_ID}`)).toBeVisible({
      timeout: READY_TIMEOUT,
    });
    await beat(page, 1_600);

    // Showcase row-hover flyout card on a bound plan (Gracefully skips if running --before).
    const quietRow = sidebar.getByTestId("sidebar-plan-item-3c8d4e5f6a7b");
    await quietRow.hover();
    await beat(page, 1_600);

    // Hover unbound plan row to reveal Bind ▾ and open bind popover.
    const unboundRow = sidebar.getByTestId("sidebar-plan-item-9a4f12e01234");
    await unboundRow.hover();
    await beat(page, 900);
    await sidebar.getByTestId("sidebar-plan-bind-9a4f12e01234").click();
    const pop = page.getByTestId("sidebar-plan-bind-popover-9a4f12e01234");
    await expect(pop).toBeVisible();
    await beat(page, 1_400);
    await pop.getByRole("button", { name: "Bind existing: sandbox" }).click();
    await expect(pop).toBeHidden();
    await beat(page, 1_400);

    // Navigate to bound plan to show unified single-row active highlight.
    await sidebar.getByTestId(`sidebar-plan-item-${PLAN_ID}`).getByRole("link").click();
    await expect(page).toHaveURL(new RegExp(`/plan/${PLAN_ID}$`));
    await beat(page, 1_800);
    return;
  }

  await page.goto(`/workspace/${PLAN_SERVER}`);
  await expect(page.getByTestId("grid-workspace-content")).toBeVisible({ timeout: READY_TIMEOUT });
  await page.getByRole("button", { name: "Toggle navigation" }).click();
  const drawer = page.getByTestId("grid-sidebar");
  await expect(drawer).toBeVisible({ timeout: READY_TIMEOUT });
  await expect(drawer.getByTestId(`sidebar-plan-item-${PLAN_ID}`)).toBeVisible();
  await beat(page, 1_800);

  await drawer.getByTestId("sidebar-plan-bind-9a4f12e01234").click();
  const pop = page.getByTestId("sidebar-plan-bind-popover-9a4f12e01234");
  await expect(pop).toBeVisible();
  await beat(page, 1_400);
  await pop.getByRole("button", { name: "Bind existing: sandbox" }).click();
  await expect(pop).toBeHidden();
  await beat(page, 1_600);
});
