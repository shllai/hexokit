/**
 * Demo: Plan DAG canvas cursor-anchored smooth wheel zoom, viewport-center
 * `+`/`−` button zoom, container-body drag-panning, and container title-bar
 * selection.
 *
 * Runs under `just demo plan-dag-zoom-pan --before --desktop-only`
 * (playwright.demo.config.ts). Desktop-only because `DagCanvas` renders on
 * desktop while mobile renders `MobilePlanView` unchanged.
 *
 * Shared setup: fully mocked by `mockPlanDag` (`../e2e/_plan-dag-mock.ts`) so
 * no live Linear API key or external workspace is touched. Uses coordinates
 * and visible text (`▭ SHL-9`) rather than new-only testids so the exact same
 * gesture script runs cleanly on both Before (base) and After (PR) builds.
 */
import { expect, test, beat } from "./_demo";
import { mockPlanDag, PLAN_ID } from "../e2e/_plan-dag-mock";

const READY_TIMEOUT = 30_000;

/**
 * Proves: on desktop `/plan/$id`, trackpad wheel zoom anchors gently under the
 * cursor instead of rocketing toward `(0, 0)`, dragging inside `SHL-9`'s
 * container body pans the canvas without selecting `SHL-9`, and clicking the
 * `▭ SHL-9` title bar selects `SHL-9` in the Issue Inspector.
 *
 * Steps:
 * 1. Open `/plan/573761b6c268` and select `SHL-22` so the Inspector shows a
 *    distinct leaf issue prior to container interactions.
 * 2. Move the cursor over `SHL-16` on the right side of the DAG and send 10
 *    small trackpad zoom-in wheel ticks (`deltaY = -8`), pause, then zoom back
 *    out (`deltaY = 8`) and click `Fit`.
 * 3. Click `+` twice to demonstrate viewport-center button zoom, then `Fit`.
 * 4. Drag `+90px, +50px` starting from the empty interior bottom strip of
 *    `container-frame-SHL-9` to demonstrate container-body panning.
 * 5. Click the `▭ SHL-9` title bar to select the container in the Inspector.
 */
test("plan DAG cursor-anchored zoom and container-body drag pan", async ({ page }) => {
  await mockPlanDag(page);
  await page.goto(`/plan/${PLAN_ID}`);

  const containerFrame = page.getByTestId("container-frame-SHL-9");
  await expect(containerFrame).toBeVisible({ timeout: READY_TIMEOUT });
  await page.getByTestId("dag-node-SHL-22").click();
  await expect(page.getByTestId("issue-inspector")).toContainText("SHL-22");
  await beat(page, 1_200);

  // 1. Trackpad wheel zoom anchored at off-origin node SHL-16
  const nodeBox = await page.getByTestId("dag-node-SHL-16").boundingBox();
  expect(nodeBox).not.toBeNull();
  const hoverX = nodeBox!.x + nodeBox!.width / 2;
  const hoverY = nodeBox!.y + nodeBox!.height / 2;
  await page.mouse.move(hoverX, hoverY, { steps: 8 });
  await beat(page, 500);

  for (let i = 0; i < 10; i++) {
    await page.mouse.wheel(0, -8);
    await page.waitForTimeout(80);
  }
  await beat(page, 1_400);

  for (let i = 0; i < 10; i++) {
    await page.mouse.wheel(0, 8);
    await page.waitForTimeout(80);
  }
  await beat(page, 1_000);

  // 2. Viewport-center button zoom, then Fit
  await page.getByRole("button", { name: "Fit DAG" }).click();
  await beat(page, 600);
  await page.getByRole("button", { name: "Zoom in" }).click();
  await beat(page, 600);
  await page.getByRole("button", { name: "Zoom in" }).click();
  await beat(page, 1_000);
  await page.getByRole("button", { name: "Fit DAG" }).click();
  await beat(page, 800);

  // 3. Drag from inside container-frame-SHL-9's empty lower body
  const frameBox = await containerFrame.boundingBox();
  expect(frameBox).not.toBeNull();
  const bodyX = frameBox!.x + frameBox!.width * 0.5;
  const bodyY = frameBox!.y + frameBox!.height - 4;
  await page.mouse.move(bodyX, bodyY, { steps: 6 });
  await page.mouse.down();
  await page.mouse.move(bodyX + 90, bodyY + 50, { steps: 12 });
  await page.mouse.up();
  await beat(page, 1_400);

  // 4. Select container via its title bar
  await containerFrame.getByText("▭ SHL-9").click();
  await expect(page.getByTestId("issue-inspector")).toContainText("Sub-Issues (1/2 Done)");
  await beat(page, 1_400);
});
