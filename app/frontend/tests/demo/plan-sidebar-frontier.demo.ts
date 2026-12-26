/**
 * Demo: `/plan/$id` sidebar-collapse fix (`gridArea: "content"`), Option A
 * semantic Frontier Filter Strip (Active / Queued / Terminal tiers, `CONTAINER`
 * excluded, zero-count buckets folded behind `+N empty`, single-row fit with
 * capacity pill at 1280px), and Plan Header cleanup (clean workspace chip,
 * no duplicate `Plan:` heading, neutral `Needs You (0)` on desktop and mobile).
 *
 * Runs under `just demo plan-sidebar-frontier [--before]`
 * (`playwright.demo.config.ts`) across desktop (1280x800) and mobile (375x812).
 *
 * Shared setup: mocked by `mockPlanDag` (`../e2e/_plan-dag-mock.ts`) with a
 * sparse bucket distribution (5 zero-count status buckets and `Needs You (0)`)
 * so `--before` visibly reproduces the wrapped 11-chip strip, noisy header, and
 * vanished `<main>` on sidebar collapse while `--after` demonstrates all fixes.
 */
import { expect, test, beat } from "./_demo";
import { mockPlanDag, PLAN_ID } from "../e2e/_plan-dag-mock";

const READY_TIMEOUT = 30_000;
const IS_BEFORE = process.env.DEMO_VARIANT === "before";

/**
 * Proves: collapsing and re-expanding the sidebar on `/plan/$id` keeps the DAG
 * and inspector visible and expands them to fill freed space; the Option A
 * Frontier Strip groups 9 status buckets, hides zero-count buckets behind
 * `+N empty` on a single 1280px row, and the Plan Header + mobile pill keep
 * zero-count `Needs You (0)` visually quiet.
 *
 * Steps:
 * 1. Mock a sparse plan with zero issues in 5 status buckets (including
 *    `HITL_ACTIONABLE`) and open `/plan/573761b6c268`.
 * 2. On desktop (1280x800): showcase the Plan Header and single-row Frontier
 *    Strip; when `+N empty` is present, expand zero-count chips in semantic
 *    tiers, select a zero-count chip, collapse back, and reset to `All`.
 * 3. Collapse the sidebar via `Toggle navigation` (reproducing the missing
 *    page on `--before` and proving expanded visibility on `--after`), then
 *    re-expand the sidebar.
 * 4. On mobile (375x812): verify the quiet neutral `Needs You (0)` pill on
 *    `Frontier` and switch to `Graph` with zero horizontal overflow.
 */
test("plan sidebar collapse fix, Option A frontier strip, and header cleanup", async ({
  page,
}, testInfo) => {
  const mobile = testInfo.project.name.includes("mobile");
  if (!mobile) {
    await page.addInitScript(() => {
      window.localStorage.setItem("hexokit-sidebar-open", "true");
    });
  }
  await mockPlanDag(page, {
    excludeBuckets: [
      "HITL_ACTIONABLE",
      "WAITING_CAPACITY",
      "BLOCKED",
      "BACKLOG",
      "CANCELED",
    ],
  });

  if (!mobile) {
    await page.goto(`/plan/${PLAN_ID}`);
    const main = page.locator("main");
    const viewport = page.getByTestId("dag-viewport");
    const inspector = page.getByTestId("issue-inspector");
    await expect(viewport).toBeVisible({ timeout: READY_TIMEOUT });
    await expect(inspector).toBeVisible();
    await beat(page, 2_000);

    const openWidth = (await main.boundingBox())?.width ?? 0;

    // Exercise Option A +N empty disclosure when present (after build).
    const emptyToggle = page.getByTestId("frontier-empty-toggle");
    if (await emptyToggle.isVisible()) {
      await emptyToggle.click();
      await expect(emptyToggle).toHaveAttribute("aria-expanded", "true");
      await beat(page, 1_600);

      await page.getByTestId("bucket-chip-BLOCKED").click();
      await beat(page, 1_000);
      await emptyToggle.click();
      await expect(page.getByTestId("bucket-chip-BLOCKED")).toBeVisible();
      await beat(page, 1_400);

      await page.getByTestId("frontier-strip").getByRole("button", { name: /^All / }).click();
      await beat(page, 1_000);
    }

    // Collapse sidebar: vanishes on --before, stays visible & expands on --after.
    await page.getByRole("button", { name: "Toggle navigation" }).click();
    await beat(page, 2_200);

    if (!IS_BEFORE) {
      await expect(main).toBeVisible();
      await expect(viewport).toBeVisible();
      await expect(inspector).toBeVisible();
      const collapsedWidth = (await main.boundingBox())?.width ?? 0;
      expect(collapsedWidth).toBeGreaterThan(openWidth + 150);
    }

    // Re-expand sidebar.
    await page.getByRole("button", { name: "Toggle navigation" }).click();
    await expect(viewport).toBeVisible({ timeout: READY_TIMEOUT });
    await beat(page, 1_600);
    return;
  }

  await page.goto(`/plan/${PLAN_ID}`);
  const mobileView = page.getByTestId("mobile-plan-view");
  await expect(mobileView).toBeVisible({ timeout: READY_TIMEOUT });
  if (!IS_BEFORE) {
    const mobilePill = page.getByTestId("mobile-plan-pill");
    await expect(mobilePill).toHaveText("Needs You (0)");
    await expect(mobilePill).not.toHaveClass(/text-accent-green/);
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth > document.documentElement.clientWidth,
    );
    expect(overflow).toBe(false);
  }
  await beat(page, 2_000);

  await page.getByRole("tab", { name: "Graph" }).click();
  await expect(page.getByTestId("mobile-graph-waves")).toBeVisible();
  await beat(page, 1_800);
});
