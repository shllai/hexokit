/**
 * Demo: clearing a plan's human blockers from the dashboard. The top bar's
 * `Plan · Needs You (3)` pill opens the Clear Queue; two decisions are answered
 * from their cards, one save fails and comes back with its text, and the third
 * blocker is taken into a tab with `Chart in Tab`.
 *
 * Runs only under `just demo plan-clear-queue` (playwright.demo.config.ts), once
 * per project (desktop 1280x800 and mobile 375x812).
 *
 * Shared setup: fully mocked by `mockPlan` (`../e2e/_plan-mock.ts`), so no tmux
 * server, backend or Linear workspace is read or written.
 */
import { test, expect, beat } from "./_demo";
import { mockPlan, SERVER } from "../e2e/_plan-mock";

const READY_TIMEOUT = 30_000;

/**
 * Proves: the pill leads to one card per human blocker with its options and
 * upstream result, answering advances at once, a rejected write returns its
 * card with the typed note, and Chart in Tab lands on the blocker's tab.
 *
 * Steps:
 * 1. Mock a plan with three decisions, the first answer rejected, and open
 *    `/default/1`; `beat()` on the pill.
 * 2. Open the drawer, unfold the upstream result, pick the second option.
 * 3. Type a note and save; `beat()` on the returned card and its error.
 * 4. Save again, then accept the second card's recommended option.
 * 5. Click `Chart in Tab` on the third card and `beat()` on the new tab with
 *    the pill at one.
 */
test("clear the queue from the pill", async ({ page }) => {
  await mockPlan(page, { failFirst: "Linear is unreachable" });
  await page.goto(`/${SERVER}/1`);
  const pill = page.getByTestId("plan-pill");
  await expect(pill).toHaveAccessibleName("Plan · Needs You (3)", { timeout: READY_TIMEOUT });
  await beat(page, 2_000);

  await pill.click();
  const drawer = page.getByRole("dialog", { name: "Clear Queue" });
  const heading = drawer.getByRole("heading", { level: 3 });
  await expect(heading).toHaveText("X-1 Where should the queue live?");
  await beat(page, 2_000);
  await drawer.getByText("X-0 result · Research the placement").click();
  await beat(page, 2_000);
  await drawer.getByText("Sidebar", { exact: true }).click();
  await drawer.getByRole("textbox").fill("Revisit after a week of use");
  await beat(page, 1_500);
  await drawer.getByRole("button", { name: "✓ Finalize & Next" }).click();

  await expect(drawer.getByRole("alert")).toContainText("Linear is unreachable");
  await beat(page, 2_500);
  await drawer.getByRole("button", { name: "✓ Finalize & Next" }).click();
  await expect(heading).toHaveText("X-2 Which key skips a card?");
  await beat(page, 2_000);
  await drawer.getByRole("button", { name: "✓ Finalize & Next" }).click();
  await expect(heading).toHaveText("X-3 Who signs off the launch?");
  await beat(page, 2_000);

  await drawer.getByRole("button", { name: "Chart in Tab" }).click();
  await expect(page).toHaveURL(new RegExp(`/${SERVER}/2$`));
  await expect(pill).toHaveAccessibleName("Plan · Needs You (1)");
  await beat(page, 2_500);
});
