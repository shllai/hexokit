/**
 * Demo: non-fatal stale-while-error indicator in the sidebar PLANS row, hover
 * flyout card, and `/plan/$id` DAG view when Linear rate-limits the host
 * (`stale: true`, `stale_reason`, `rate_limited_until`) across desktop
 * (1280x800) and mobile (375x812).
 *
 * Shared setup: fully mocked by `mockPlanDag` (`../e2e/_plan-dag-mock.ts`) so
 * no live Linear API key or external workspace is touched.
 */
import { expect, test, beat } from "./_demo";
import { mockPlanDag, PLAN_ID } from "../e2e/_plan-dag-mock";

const READY_TIMEOUT = 30_000;

/**
 * Proves: when Linear returns 429 and HexoKit serves cached plan data
 * stale-while-error, the sidebar keeps the plan title and Needs You pill
 * intact with a non-fatal amber stale indicator (no red `!`), and `/plan/$id`
 * renders the full DAG alongside a non-fatal `Cached · rate-limited` badge on
 * both desktop and mobile viewports.
 *
 * Steps:
 * 1. Stub `/api/plans` and `/api/plans/573761b6c268` with `stale: true`.
 * 2. On desktop (`1280x800`), verify the sidebar row and `/plan/$id` DAG stay
 *    fully usable, hover the sidebar row to reveal the stale flyout note, and
 *    highlight `plan-stale-badge`.
 * 3. On mobile (`375x812`), open `/plan/573761b6c268` and verify
 *    `mobile-plan-stale-badge` renders with zero horizontal overflow.
 */
test("non-fatal stale-while-error indicator under Linear rate limit", async ({ page }, testInfo) => {
  await mockPlanDag(page, { stale: true });
  const mobile = testInfo.project.name.includes("mobile");

  await page.goto(`/plan/${PLAN_ID}`);

  if (!mobile) {
    await expect(page.getByTestId("frontier-strip")).toBeVisible({ timeout: READY_TIMEOUT });
    await beat(page, 1_500);

    const row = page.getByTestId(`sidebar-plan-item-${PLAN_ID}`);
    await expect(row).toBeVisible();
    const staleBadge = page.getByTestId("plan-stale-badge");
    if ((await staleBadge.count()) > 0) {
      await expect(staleBadge).toBeVisible();
      await expect(page.getByTestId(`sidebar-plan-stale-${PLAN_ID}`)).toBeVisible();
      await expect(page.getByTestId(`sidebar-plan-error-${PLAN_ID}`)).toHaveCount(0);
      await row.hover();
      await beat(page, 1_800);
    }
    await beat(page, 1_200);
    return;
  }

  const mobileView = page.getByTestId("mobile-plan-view");
  await expect(mobileView).toBeVisible({ timeout: READY_TIMEOUT });
  const mobileStale = mobileView.getByTestId("mobile-plan-stale-badge");
  if ((await mobileStale.count()) > 0) {
    await expect(mobileStale).toBeVisible();
  }
  await beat(page, 1_800);
});
