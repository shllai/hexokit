/**
 * Demo: Clear Queue gate rejection with an inline denial reason and
 * Principle #7 Explanation rendering (`Why:` / `Next:`) on blocker cards.
 *
 * Runs under `just demo plan-clear-queue-reject` (`playwright.demo.config.ts`)
 * across desktop (1280x800) and mobile (375x812) viewports.
 *
 * Shared setup: fully mocked by `mockPlan` (`../e2e/_plan-mock.ts`) with
 * `gateFirst: true`, so no live tmux server, backend, or Linear API is touched.
 */
import { test, expect, beat } from "./_demo";
import { mockPlan, SERVER } from "../e2e/_plan-mock";

const READY_TIMEOUT = 30_000;

/**
 * Proves: Clear Queue cards display `Explanation` (`Why:` and `Next:`), and a
 * `gate` card exposes a `Reject` action whose inline denial-reason prompt
 * posts to `/issues/<key>/reject` and advances the sweep.
 *
 * Steps:
 * 1. Mock a plan starting with an open `gate` (`G-1`) followed by decisions,
 *    open `/${SERVER}/1`, and click the `Plan · Needs You (4)` pill.
 * 2. Verify `G-1` renders its `Why:` and `Next:` explanation and `Approve` /
 *    `Reject` buttons.
 * 3. Click `Reject`, type a denial reason in the inline prompt, wait for
 *    arming, and click `Confirm Reject`.
 * 4. Verify `POST /reject` recorded `{ key: "G-1", reason: "Scope exceeds Q1 budget" }`
 *    and the sweep advances to `X-1` with its explanation visible.
 */
test("reject a gate card with denial reason and show explanations", async ({ page }) => {
  const stub = await mockPlan(page, { gateFirst: true });
  await page.goto(`/${SERVER}/1`);
  const pill = page.getByTestId("plan-pill");
  await expect(pill).toHaveAccessibleName("Plan · Needs You (4)", { timeout: READY_TIMEOUT });
  await beat(page, 1_500);

  await pill.click();
  const drawer = page.getByRole("dialog", { name: "Clear Queue" });
  const heading = drawer.getByRole("heading", { level: 3 });
  await expect(heading).toHaveText("G-1 Approve production rollout?");

  const explanation = drawer.getByTestId("card-explanation");
  await expect(explanation).toContainText("Why: unblocked gate awaiting human authorization");
  await expect(explanation).toContainText("Next: human approves (xk plan answer) or rejects (xk plan reject)");
  await expect(drawer.getByRole("button", { name: "Approve" })).toBeVisible();
  await beat(page, 2_000);

  await drawer.getByRole("button", { name: "Reject" }).click();
  const reasonInput = drawer.getByPlaceholder("Why is this gate denied?");
  await reasonInput.fill("Scope exceeds Q1 budget");
  await beat(page, 1_500);

  // Respect arming guard (ARM_MS = 400ms) before clicking Confirm Reject.
  await page.waitForTimeout(450);
  await drawer.getByRole("button", { name: "Confirm Reject" }).click();

  await expect(heading).toHaveText("X-1 Where should the queue live?");
  await expect(drawer.getByTestId("card-explanation")).toContainText("Why: unblocked decision awaiting human choice");
  expect(stub.rejects).toEqual([{ key: "G-1", reason: "Scope exceeds Q1 budget" }]);
  await expect(pill).toHaveAccessibleName("Plan · Needs You (3)");
  await beat(page, 2_000);
});
