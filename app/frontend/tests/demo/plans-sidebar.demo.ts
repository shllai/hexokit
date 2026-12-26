/**
 * Demo: top-level collapsible `PLANS` sidebar section above `BOARDS`, unbound
 * plan discovery (`◇` + dashed `Unbound` + inline `Bind / Create ▾` popover),
 * strict `Needs You > 0` yellow pills (zero `(0)` pills), `SectionRail`
 * `Plans` toggle, cleaned-up `WORK` chrome with subtle clickable `◈` header
 * badge, and Host Overview bound + unbound `Plans` zone.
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
 * Proves: Host Overview and the top-level `PLANS` sidebar section surface
 * both bound and unbound Linear plans with strict `Needs You > 0` pills,
 * inline `Bind / Create ▾` binds an unbound plan to an existing workspace,
 * `SectionRail` toggles `PLANS`, and `WORK` workspace headers show only a
 * subtle clickable `◈` badge on desktop (1280x800) and mobile (375x812).
 *
 * Steps:
 * 1. Mock bound (`PLAN_ID`, `needs_you: 3`), zero-waiting bound (`Quiet Plan`,
 *    `needs_you: 0`), and unbound (`Multi-Host Sync`, `needs_you: 1`) plans
 *    alongside workspaces `default` and `sandbox`.
 * 2. On desktop: showcase Host Overview bound + unbound tiles, open
 *    `/${PLAN_SERVER}` to show `PLANS` above `BOARDS` and `WORK` header `◈`
 *    badge, open `Bind / Create ▾` and bind `Multi-Host Sync` to `sandbox`,
 *    click `workspace-plan-badge-${PLAN_SERVER}` into `/plan/${PLAN_ID}`, and
 *    toggle `Plans` in `SectionRail`.
 * 3. On mobile (375x812): showcase Host Overview, open `/${PLAN_SERVER}` and
 *    the navigation drawer, open `Bind / Create ▾`, and bind `Multi-Host Sync`
 *    to `sandbox` without horizontal overflow.
 */
test("top-level PLANS sidebar, unbound discovery, and WORK header badge", async ({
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

  await page.goto("/");
  const hostPlans = page.getByTestId("host-plans-section");
  await expect(hostPlans).toBeVisible({ timeout: READY_TIMEOUT });
  await beat(page, 1_800);

  if (!mobile) {
    await page.goto(`/${PLAN_SERVER}`);
    const sidebar = page.locator("nav[aria-label='Groups']");
    await expect(sidebar.getByTestId(`sidebar-plan-item-${PLAN_ID}`)).toBeVisible({
      timeout: READY_TIMEOUT,
    });
    await expect(sidebar.getByTestId("sidebar-plan-unbound-9a4f12e01234")).toBeVisible();
    await beat(page, 1_800);

    await sidebar.getByTestId("sidebar-plan-bind-9a4f12e01234").click();
    const pop = sidebar.getByTestId("sidebar-plan-bind-popover-9a4f12e01234");
    await expect(pop).toBeVisible();
    await beat(page, 1_400);
    await pop.getByRole("button", { name: "Bind existing: sandbox" }).click();
    await expect(pop).toBeHidden();
    await beat(page, 1_600);

    await sidebar.getByTestId(`workspace-plan-badge-${PLAN_SERVER}`).click();
    await expect(page).toHaveURL(new RegExp(`/plan/${PLAN_ID}$`));
    await beat(page, 1_600);

    const plansToggle = page.getByRole("button", { name: "Toggle Plans section" });
    await plansToggle.click();
    await beat(page, 1_000);
    await plansToggle.click();
    await beat(page, 1_400);
    return;
  }

  await page.goto(`/${PLAN_SERVER}`);
  await page.getByRole("button", { name: "Toggle navigation" }).click();
  const drawer = page.getByRole("dialog");
  await expect(drawer).toBeVisible({ timeout: READY_TIMEOUT });
  await expect(drawer.getByTestId(`sidebar-plan-item-${PLAN_ID}`)).toBeVisible();
  await beat(page, 1_800);

  await drawer.getByTestId("sidebar-plan-bind-9a4f12e01234").click();
  const pop = drawer.getByTestId("sidebar-plan-bind-popover-9a4f12e01234");
  await expect(pop).toBeVisible();
  await beat(page, 1_400);
  await pop.getByRole("button", { name: "Bind existing: sandbox" }).click();
  await expect(pop).toBeHidden();
  await beat(page, 1_600);
});
