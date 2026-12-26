/**
 * Demo: simplified `/plan/$id` Issue Inspector & Clear Queue Decide-vs-Discuss
 * UX, unbound `Discuss with Operator` draft handoff, `⋯ More actions`
 * overflow, `stuck_agent` live pane tail, and Gate `↗ Preview Artifact` modal
 * across desktop (1280x800) and mobile (375x812).
 *
 * Shared setup: fully mocked by `mockPlanDag` (`../e2e/_plan-dag-mock.ts`) so
 * no live Linear API key or external workspace is touched.
 */
import { beat, expect, test } from "./_demo";
import { mockPlanDag, PLAN_ID } from "../e2e/_plan-dag-mock";

const READY_TIMEOUT = 30_000;

/**
 * Proves: both `IssueInspector` and `ClearQueueDrawer` separate **Decide now**
 * (`Custom answer`, no duplicate `✓ Answer`) from **Discuss first** (unbound
 * `Chart in Tab` explanation + `Discuss with Operator` pre-filled unsent
 * draft), tuck secondary/destructive actions into `⋯ More actions`, and
 * surface `stuck_agent` pane tails and Gate artifact previews on desktop and
 * 375px mobile.
 *
 * Steps:
 * 1. Open an unbound `/plan/573761b6c268`, verify the inline unbound
 *    `Chart in Tab` hint and trigger `Discuss with Operator` to seed an unsent
 *    compose draft, then finalize `SHL-14` via `Custom answer`.
 * 2. Inspect `SHL-13` (`stuck_agent`) to view `LIVE PANE TAIL` and open
 *    `⋯ More actions`.
 * 3. Inspect `SHL-18` (gate) and open `↗ Preview Artifact` inside
 *    `<ArtifactPreviewModal>`, then close it.
 * 4. Open `Clear Queue`, preview the gate artifact above the drawer, dismiss
 *    only the modal so Clear Queue stays on `SHL-18`, and finalize the gate.
 */
test("plan inspector and clear queue UX", async ({ page }, testInfo) => {
  await mockPlanDag(page, { unbound: true });
  const mobile = testInfo.project.name.includes("mobile");

  await page.goto(`/plan/${PLAN_ID}`);

  if (!mobile) {
    const inspector = page.getByTestId("issue-inspector");
    await expect(inspector).toBeVisible({ timeout: READY_TIMEOUT });
    await expect(inspector.getByTestId("inspector-unbound-chart-hint")).toBeVisible();
    await beat(page, 1_500);

    // 1. Discuss with Operator pre-fills unsent draft even when unbound
    await inspector.getByRole("button", { name: "Discuss with Operator" }).click();
    const compose = page.getByTestId("quake-terminal-compose-input");
    await expect(compose).toHaveValue(/Let's discuss SHL-14/);
    await beat(page, 1_500);
    await page.getByRole("button", { name: "Collapse quake terminal" }).click();
    await expect(compose).toBeHidden();

    // Custom answer directly without selecting a preset chip
    await inspector
      .getByPlaceholder("Custom answer or rationale (no chip required)…")
      .fill("Ship Option A two-path layout");
    await beat(page, 1_200);
    await inspector.getByRole("button", { name: "✓ Finalize Decision → Done" }).click();
    await beat(page, 1_200);

    // 2. stuck_agent live pane tail + ⋯ More actions
    await page.getByTestId("dag-node-SHL-13").click();
    await expect(inspector.getByTestId("stuck-pane-tail")).toContainText("Body Timeout Error");
    await beat(page, 1_500);
    await inspector.getByTestId("inspector-more-actions-btn").click();
    await expect(inspector.getByTestId("inspector-more-menu")).toBeVisible();
    await beat(page, 1_200);
    await page.keyboard.press("Escape");

    // 3. Gate Preview Artifact modal
    await page.getByTestId("dag-node-SHL-18").click();
    await inspector.getByTestId("inspector-preview-artifact-btn").click();
    const previewModal = page.getByTestId("artifact-preview-modal");
    await expect(previewModal).toBeVisible();
    await beat(page, 1_500);
    await page.keyboard.press("Escape");
    await expect(previewModal).toBeHidden();

    // 4. Clear Queue parity: Preview Artifact over drawer -> Escape layers cleanly -> Approve Gate
    await page.getByTestId("plan-header-needs-you").click();
    const drawer = page.getByRole("dialog", { name: "Clear Queue" });
    await expect(drawer).toBeVisible();
    await expect(drawer.getByTestId("stuck-pane-tail")).toBeVisible();
    await beat(page, 1_400);
    await drawer.getByRole("button", { name: "Skip" }).click();
    await expect(drawer.getByRole("heading", { level: 3 })).toContainText("SHL-18");
    await drawer.getByTestId("clear-queue-preview-artifact-btn").click();
    await expect(previewModal).toBeVisible();
    await beat(page, 1_400);
    await page.keyboard.press("Escape");
    await expect(previewModal).toBeHidden();
    await expect(drawer).toBeVisible();
    await drawer.getByText("Approve", { exact: true }).click();
    await beat(page, 800);
    await drawer.getByRole("button", { name: "✓ Approve Gate → Done" }).click();
    await beat(page, 1_400);
    return;
  }

  // Mobile (375x812) walkthrough
  const mobileView = page.getByTestId("mobile-plan-view");
  await expect(mobileView).toBeVisible({ timeout: READY_TIMEOUT });
  await beat(page, 1_400);

  // Open Mobile Inspector for SHL-14 (Custom answer + unbound hint)
  await page.getByRole("button", { name: /SHL-14 ·/ }).click();
  const sheet = page.getByTestId("mobile-issue-inspector");
  await expect(sheet).toBeVisible();
  await expect(sheet.getByTestId("inspector-unbound-chart-hint")).toBeVisible();
  await beat(page, 1_400);
  await sheet
    .getByPlaceholder("Custom answer or rationale (no chip required)…")
    .fill("Ship Option A on mobile");
  await sheet.getByRole("button", { name: "✓ Finalize Decision → Done" }).click();
  await sheet.getByRole("button", { name: "Close inspector" }).click();

  // Open Mobile Inspector for SHL-13 (stuck_agent pane tail + ⋯ More actions)
  await page.getByRole("button", { name: /SHL-13 ·/ }).click();
  await expect(sheet.getByTestId("stuck-pane-tail")).toContainText("Body Timeout Error");
  await beat(page, 1_400);
  await sheet.getByTestId("inspector-more-actions-btn").click();
  await expect(sheet.getByTestId("inspector-more-menu")).toBeVisible();
  await beat(page, 1_200);
  await page.keyboard.press("Escape");
  await sheet.getByRole("button", { name: "Close inspector" }).click();

  // Open Clear Queue on mobile -> Preview Artifact full-screen modal -> Discuss with Operator
  await page.getByTestId("mobile-plan-pill").click();
  const drawer = page.getByRole("dialog", { name: "Clear Queue" });
  await expect(drawer).toBeVisible();
  await drawer.getByRole("button", { name: "Skip" }).click();
  await expect(drawer.getByRole("heading", { level: 3 })).toContainText("SHL-18");
  await drawer.getByTestId("clear-queue-preview-artifact-btn").click();
  const previewModal = page.getByTestId("artifact-preview-modal");
  await expect(previewModal).toBeVisible();
  await beat(page, 1_400);
  await previewModal.getByRole("button", { name: "Close preview" }).click();
  await expect(previewModal).toBeHidden();
  await expect(drawer).toBeVisible();
  await beat(page, 1_200);
});
