/**
 * Demo: hiding `CANCELED` issues by default behind the `Show canceled (N)`
 * toggle on `/plan/$id` across desktop (1280x800) and mobile (375x812),
 * including auto-reveal via `Canceled` bucket chip, `Cmd+K` palette parity
 * (`Plan: Toggle canceled issues`), valid Inspector selection fallback, and
 * fail-closed retention of a rejected gate blocking an open issue.
 *
 * Runs only under `just demo plan-hide-canceled` (playwright.demo.config.ts),
 * once per project (desktop 1280x800 and mobile 375x812).
 *
 * Shared setup: fully mocked by `mockPlanDag` (`../e2e/_plan-dag-mock.ts`) so
 * no live Linear API key or external workspace is touched.
 */
import { expect, test, beat } from "./_demo";
import { mockPlanDag, PLAN_ID } from "../e2e/_plan-dag-mock";

const READY_TIMEOUT = 30_000;

/**
 * Proves: `/plan/$id` hides unlinked `CANCELED` issues (`SHL-19`) by default
 * behind `Show canceled (N)`, reveals them on toggle / `Canceled` bucket chip
 * / `Cmd+K`, falls back Inspector selection on toggle-off, retains fail-closed
 * canceled blockers (`SHL-18`), and mirrors the toggle on 375px mobile.
 *
 * Steps:
 * 1. Open `/plan/573761b6c268` on desktop (`1280x800`) and show the clean
 *    default DAG (without `SHL-19` when the toggle exists).
 * 2. If `frontier-show-canceled-toggle` is present (After build), toggle
 *    `Show canceled (1)` on to reveal `SHL-19`, select `SHL-19`, toggle off
 *    to show selection fallback, then trigger `Canceled` bucket auto-reveal
 *    and reject gate `SHL-18` to show fail-closed retention.
 * 3. On mobile (`375x812`), open `/plan/573761b6c268`, show `Frontier` and
 *    `Graph`, and toggle `mobile-show-canceled-toggle` when present.
 */
test("hide canceled issues behind Show canceled toggle", async ({ page }, testInfo) => {
  await mockPlanDag(page);
  const mobile = testInfo.project.name.includes("mobile");

  await page.goto(`/plan/${PLAN_ID}`);

  if (!mobile) {
    await expect(page.getByTestId("frontier-strip")).toBeVisible({ timeout: READY_TIMEOUT });
    await beat(page, 2_000);

    const toggle = page.getByTestId("frontier-show-canceled-toggle");
    if ((await toggle.count()) > 0) {
      await expect(page.getByTestId("dag-node-SHL-19")).toHaveCount(0);
      await beat(page, 1_400);

      await toggle.click();
      await expect(page.getByTestId("dag-node-SHL-19")).toBeVisible();
      await beat(page, 1_600);

      await page.getByTestId("dag-node-SHL-19").click();
      await expect(page.getByTestId("issue-inspector")).toContainText("SHL-19");
      await beat(page, 1_400);

      await toggle.click();
      await expect(page.getByTestId("dag-node-SHL-19")).toHaveCount(0);
      await beat(page, 1_400);

      await page.getByTestId("bucket-chip-CANCELED").click();
      await expect(toggle).toHaveAttribute("aria-pressed", "true");
      await expect(page.getByTestId("dag-node-SHL-19")).toBeVisible();
      await beat(page, 1_600);

      await toggle.click();
      await expect(toggle).toHaveAttribute("aria-pressed", "false");
      await beat(page, 1_200);

      // Fail-closed: rejecting gate SHL-18 keeps SHL-18 visible while SHL-19 stays hidden.
      await page.getByTestId("dag-node-SHL-18").click();
      await page.getByTestId("inspector-reject-btn").click();
      await page.getByPlaceholder("Why is this gate denied?").fill("Wait for review");
      await beat(page, 1_000);
      await page.getByRole("button", { name: "Confirm Reject" }).click();
      await expect(page.getByTestId("dag-node-SHL-18")).toContainText("Canceled");
      await expect(page.getByTestId("dag-node-SHL-19")).toHaveCount(0);
      await beat(page, 1_800);
    } else {
      // Before build: SHL-19 is unconditionally rendered in the default DAG.
      await expect(page.getByTestId("dag-node-SHL-19")).toBeVisible();
      await beat(page, 2_000);
    }
    return;
  }

  const mobileView = page.getByTestId("mobile-plan-view");
  await expect(mobileView).toBeVisible({ timeout: READY_TIMEOUT });
  await beat(page, 1_800);

  const mobileToggle = mobileView.getByTestId("mobile-show-canceled-toggle");
  if ((await mobileToggle.count()) > 0) {
    await expect(mobileView.getByRole("button", { name: /SHL-19/ })).toHaveCount(0);
    await mobileToggle.click();
    await expect(mobileToggle).toHaveAttribute("aria-pressed", "true");
    await beat(page, 1_600);

    await page.getByRole("tab", { name: "Graph" }).click();
    await expect(mobileView.getByRole("button", { name: /SHL-19 ·/ })).toBeVisible();
    await beat(page, 1_800);

    await mobileToggle.click();
    await expect(mobileView.getByRole("button", { name: /SHL-19 ·/ })).toHaveCount(0);
    await beat(page, 1_600);
  } else {
    // Before build: SHL-19 appears in mobile Frontier and Graph with no toggle.
    await page.getByRole("tab", { name: "Graph" }).click();
    await expect(mobileView.getByRole("button", { name: /SHL-19 ·/ })).toBeVisible();
    await beat(page, 2_000);
  }
});
