/**
 * Demo: dedicated `/plan/$id` Plan Machine DAG view, live `merge_mode`
 * policy selector, `CONTAINER` parent→sub-issue frame, right-side Issue
 * Inspector with Principle #7 explainability & gate Approve/Reject,
 * `Project.content` Map drawer, integrated Clear Queue drawer (including
 * close → reopen), Host Overview `Plans` section, and 375px mobile
 * `Frontier | Graph` toggle.
 *
 * Runs only under `just demo plan-dag` (playwright.demo.config.ts), once per
 * project (desktop 1280x800 and mobile 375x812).
 *
 * Shared setup: fully mocked by `mockPlanDag` (`../e2e/_plan-dag-mock.ts`) so
 * no live Linear API key or external workspace is touched.
 */
import { expect, test, beat } from "./_demo";
import { mockPlanDag, PLAN_ID } from "../e2e/_plan-dag-mock";

const READY_TIMEOUT = 30_000;

/**
 * Proves: Host Overview navigates into `/plan/$id`, desktop shows the grouped
 * Option A DAG with `CONTAINER` frames, changing `merge_mode` updates stacked
 * edges live, Inspector shows explainability & gate Reject alongside Clear
 * Queue, and 375px mobile provides `Frontier | Graph` + Mobile Inspector.
 *
 * Steps:
 * 1. Mock the Plan Machine APIs and open `/` (Host Overview); on desktop
 *    showcase the `Plans` tile and click into `/plan/573761b6c268`.
 * 2. On desktop: switch `merge_mode` to `stacked-prs`, inspect `SHL-9`
 *    (`CONTAINER`) and `SHL-22` (`explanation`), toggle `Map`, open Clear
 *    Queue to answer `SHL-14`, then select gate `SHL-18` and reject it.
 * 3. On mobile (375x812): open `/plan/573761b6c268`, switch `merge_mode` to
 *    `stacked-prs`, toggle to `Graph`, tap `SHL-22` to inspect explainability,
 *    then close the Mobile Inspector sheet.
 */
test("plan DAG view and merge_mode control", async ({ page }, testInfo) => {
  await mockPlanDag(page);
  const mobile = testInfo.project.name.includes("mobile");

  if (!mobile) {
    await page.goto("/");
    const plansSection = page.getByTestId("host-plans-section");
    await expect(plansSection).toBeVisible({ timeout: READY_TIMEOUT });
    await beat(page, 1_800);

    await page.getByTestId(`host-plan-tile-${PLAN_ID}`).click();
    await expect(page).toHaveURL(new RegExp(`/plan/${PLAN_ID}$`));
    await expect(page.getByTestId("container-frame-SHL-9")).toBeVisible({
      timeout: READY_TIMEOUT,
    });
    await beat(page, 2_000);

    await page.getByLabel("merge_mode policy selector").selectOption("stacked-prs");
    await expect(page.locator('[data-edge-id="SHL-8->SHL-7"]')).toHaveAttribute(
      "data-edge-status",
      "stacked",
    );
    await beat(page, 2_000);

    await page.getByTestId("container-header-SHL-9").click();
    await expect(page.getByTestId("issue-inspector")).toContainText("Sub-Issues (1/2 Done)");
    await beat(page, 1_600);

    await page.getByTestId("dag-node-SHL-22").click();
    await expect(page.getByTestId("inspector-explanation")).toBeVisible();
    await beat(page, 1_600);

    await page.getByRole("button", { name: "☰ Map" }).click();
    await expect(page.getByTestId("plan-map-drawer")).toBeVisible();
    await beat(page, 1_600);
    await page.getByRole("button", { name: "☰ Map" }).click();

    await page.getByTestId("plan-header-needs-you").click();
    const drawer = page.getByRole("dialog", { name: "Clear Queue" });
    await expect(drawer).toBeVisible();
    await beat(page, 1_600);
    await drawer.getByRole("button", { name: "✓ Finalize & Next" }).click();
    await beat(page, 1_400);
    await page.keyboard.press("Escape");
    await expect(drawer).toBeHidden();

    // Gate Reject in Inspector -> fail-closed cascade on SHL-17
    await page.getByTestId("dag-node-SHL-18").click();
    await page.getByTestId("inspector-reject-btn").click();
    await page.getByPlaceholder("Why is this gate denied?").fill("Wait for security review");
    await beat(page, 1_200);
    await page.getByRole("button", { name: "Confirm Reject" }).click();
    await expect(page.getByTestId("dag-node-SHL-18")).toContainText("Canceled");
    await beat(page, 1_800);
    return;
  }

  await page.goto(`/plan/${PLAN_ID}`);
  const mobileView = page.getByTestId("mobile-plan-view");
  await expect(mobileView).toBeVisible({ timeout: READY_TIMEOUT });
  await beat(page, 2_000);

  await mobileView.getByLabel("merge_mode policy selector").selectOption("stacked-prs");
  await beat(page, 1_500);

  await page.getByRole("tab", { name: "Graph" }).click();
  await expect(page.getByTestId("mobile-graph-waves")).toBeVisible();
  await beat(page, 1_800);

  await page.getByRole("button", { name: /SHL-22 ·/ }).click();
  const sheet = page.getByTestId("mobile-issue-inspector");
  await expect(sheet).toBeVisible();
  await expect(sheet.getByTestId("inspector-explanation")).toBeVisible();
  await beat(page, 1_800);
  await sheet.getByRole("button", { name: "Close inspector" }).click();
  await expect(sheet).toBeHidden();
  await beat(page, 1_200);
});
