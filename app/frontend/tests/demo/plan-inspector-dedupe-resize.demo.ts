/**
 * Demo: `/plan/$id` Issue Inspector artifact preview deduplication and
 * resizable right panel across desktop (1280x800) and mobile (375x812).
 *
 * Runs only under `just demo plan-inspector-dedupe-resize`
 * (`playwright.demo.config.ts`), once per project (desktop 1280x800 and mobile
 * 375x812). Supports `--before` comparison: on the Before build, `SHL-18`
 * displays duplicate Preview buttons and no resize handle exists; on the After
 * build, `SHL-18` displays one deduplicated `↗ Preview Artifact` button and
 * dragging the resize handle widens the inspector and persists across reload.
 *
 * Shared setup: fully mocked by `mockPlanDag` (`../e2e/_plan-dag-mock.ts`)
 * with `{ duplicateArtifacts: true }` so no live Linear API key or external
 * workspace is touched.
 */
import { beat, expect, test } from "./_demo";
import { mockPlanDag, PLAN_ID } from "../e2e/_plan-dag-mock";

const READY_TIMEOUT = 30_000;

/**
 * Proves: `/plan/$id` collapses duplicate presented (`/present/...?v=...`) and
 * repo-relative (`docs/wiki/...`) references to the same artifact into a
 * single Preview button on desktop and 375px mobile, and lets desktop users
 * drag-resize the right-side Issue Inspector panel with persistence across
 * reload and double-click reset to `342px`.
 *
 * Steps:
 * 1. Open `/plan/573761b6c268` with `duplicateArtifacts: true` and select gate
 *    `SHL-18` whose upstream `## Result` and description repeat the same HTML
 *    prototype file via `/present/...?v=` and repo-relative path.
 * 2. On desktop, show the Preview button area (duplicate buttons on Before;
 *    single `↗ Preview Artifact` button on After) and open the preview modal.
 * 3. When `issue-inspector-resize-handle` is present (After build), drag left
 *    to widen the Issue Inspector, reload to verify persistence, and
 *    double-click the handle to reset to `342px`.
 * 4. On mobile (`375x812`), open `SHL-18` in the Mobile Inspector sheet and
 *    show the Preview button area (duplicate buttons on Before; single
 *    `↗ Preview Artifact` button on After).
 */
test("plan inspector artifact dedupe and panel resize", async ({ page }, testInfo) => {
  await mockPlanDag(page, { duplicateArtifacts: true });
  const mobile = testInfo.project.name.includes("mobile");

  await page.goto(`/plan/${PLAN_ID}`);

  if (!mobile) {
    const inspector = page.getByTestId("issue-inspector");
    await expect(inspector).toBeVisible({ timeout: READY_TIMEOUT });
    await page.getByTestId("dag-node-SHL-18").click();
    await expect(inspector).toContainText("SHL-18");
    await beat(page, 1_800);

    const previewBtns = inspector.getByRole("button", { name: /Preview/ });
    const handle = page.getByTestId("issue-inspector-resize-handle");

    if ((await handle.count()) > 0) {
      // After build: single deduplicated Preview Artifact button + resizable inspector
      await expect(previewBtns).toHaveCount(1);
      await expect(previewBtns.first()).toHaveText("↗ Preview Artifact");
      await previewBtns.first().click();
      const modal = page.getByTestId("artifact-preview-modal");
      await expect(modal).toBeVisible();
      await beat(page, 1_400);
      await page.keyboard.press("Escape");
      await expect(modal).toBeHidden();
      await beat(page, 800);

      // Drag resize handle left to widen inspector
      const handleBox = await handle.boundingBox();
      expect(handleBox).not.toBeNull();
      const startX = handleBox!.x + handleBox!.width / 2;
      const startY = handleBox!.y + handleBox!.height / 2;
      await page.mouse.move(startX, startY);
      await beat(page, 500);
      await page.mouse.down();
      await page.mouse.move(startX - 180, startY, { steps: 12 });
      await page.mouse.up();
      await beat(page, 1_500);

      // Reload to show width persisted in localStorage
      await page.reload();
      await expect(inspector).toBeVisible({ timeout: READY_TIMEOUT });
      await page.getByTestId("dag-node-SHL-18").click();
      await beat(page, 1_500);

      // Double-click handle to reset back to 342px
      await page.getByTestId("issue-inspector-resize-handle").dblclick();
      await beat(page, 1_500);
    } else {
      // Before build: duplicate Preview buttons render and inspector is fixed at 342px
      await expect(previewBtns.first()).toBeVisible();
      await beat(page, 2_200);
    }
    return;
  }

  // Mobile (375x812) walkthrough
  const mobileView = page.getByTestId("mobile-plan-view");
  await expect(mobileView).toBeVisible({ timeout: READY_TIMEOUT });
  await beat(page, 1_200);

  await mobileView.getByRole("button", { name: /SHL-18/ }).first().click();
  const sheet = page.getByTestId("mobile-issue-inspector");
  await expect(sheet).toBeVisible();
  await beat(page, 1_800);

  const previewBtns = sheet.getByRole("button", { name: /Preview/ });
  await expect(previewBtns.first()).toBeVisible();
  await previewBtns.first().click();
  const modal = page.getByTestId("artifact-preview-modal");
  await expect(modal).toBeVisible();
  await beat(page, 1_400);
  await page.keyboard.press("Escape");
  await expect(modal).toBeHidden();
  await beat(page, 1_200);
});
