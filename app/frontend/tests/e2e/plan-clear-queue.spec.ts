/**
 * The Clear Queue: the top-bar pill, the drawer's sweep over a plan's human
 * blockers, Chart in Tab and the palette entries, at desktop and 375px.
 *
 * Shared setup: fully mocked by `mockPlan` (`_plan-mock.ts`): `/api/servers`,
 * the plan routes (`/api/plans…`), `/api/windows/*\/select*`, `/ws/terminals`
 * and `/ws/state` are stubbed per test, so no tmux server, backend or Linear
 * workspace is touched. The plan stub is stateful: an accepted write removes its
 * card and pushes a `plans` event.
 */
import { test, expect, type Page } from "@playwright/test";
import { mockPlan, SERVER } from "./_plan-mock";
import { openPalette } from "./_ready";

async function openFromPill(page: Page) {
  await page.goto(`/${SERVER}/1`);
  const pill = page.getByTestId("plan-pill");
  await expect(pill).toHaveAccessibleName("Plan · Needs You (3)", { timeout: 10_000 });
  await pill.click();
  const drawer = page.getByRole("dialog", { name: "Clear Queue" });
  await expect(drawer).toBeVisible();
  await expect(drawer.getByRole("heading", { level: 3 })).toHaveText("X-1 Where should the queue live?");
  return drawer;
}

const VIEWPORTS = [
  { name: "desktop", viewport: { width: 1280, height: 800 } },
  { name: "375px", viewport: { width: 375, height: 812 } },
];

for (const { name, viewport } of VIEWPORTS) {
  test.describe(`Clear Queue (${name})`, () => {
    test.use({ viewport });

    /**
     * Proves: the pill counts the human blockers and opens the drawer, three
     * cards can be answered in one pass by key and by button, the drawer then
     * says nothing needs you, and closing it restores the URL.
     *
     * Steps:
     * 1. Mock a plan with three decision blockers and open `/default/1`.
     * 2. Click the pill, press `2` then `Ctrl+Enter` on the first card.
     * 3. Click `Save & Next` on the second card's recommended option.
     * 4. Type a custom answer on the third card and save it.
     * 5. Assert the three recorded answers, the empty state, the URL's
     *    `plan=queue`, and after `Escape` the pill at zero with no `plan` param.
     */
    test("sweeps three blockers from the pill", async ({ page }) => {
      const stub = await mockPlan(page);
      const drawer = await openFromPill(page);
      const heading = drawer.getByRole("heading", { level: 3 });
      await expect(drawer.getByText("1 of 3")).toBeVisible();
      await expect(page).toHaveURL(/plan=queue/);

      await page.keyboard.press("2");
      await page.keyboard.press("Control+Enter");
      await expect(heading).toHaveText("X-2 Which key skips a card?");
      await drawer.getByRole("button", { name: "Save & Next" }).click();
      await expect(heading).toHaveText("X-3 Who signs off the launch?");
      await drawer.getByLabel("Your answer").fill("The launch owner");
      await drawer.getByRole("button", { name: "Save & Next" }).click();

      await expect(drawer.getByText("Nothing needs you")).toBeVisible();
      expect(stub.answers).toEqual([
        { key: "X-1", result: "- **Outcome:** Sidebar" },
        { key: "X-2", result: "- **Outcome:** S" },
        { key: "X-3", result: "- **Outcome:** The launch owner" },
      ]);

      await page.keyboard.press("Escape");
      await expect(drawer).toBeHidden();
      await expect(page).not.toHaveURL(/plan=/);
      await expect(page.getByTestId("plan-pill")).toHaveAccessibleName("Plan · Needs You (0)");
    });

    /**
     * Proves: a rejected write brings its card back with the server's error and
     * the text that was typed.
     *
     * Steps:
     * 1. Mock the plan so the first answer is rejected with "Linear is down".
     * 2. Open the drawer, type a note on the first card and save.
     * 3. Assert the first card is back with the error and the note, then save
     *    again and assert the second card shows.
     */
    test("returns a card whose save failed", async ({ page }) => {
      await mockPlan(page, "Linear is down");
      const drawer = await openFromPill(page);
      const note = drawer.getByRole("textbox");
      await note.fill("keep it small");
      await drawer.getByRole("button", { name: "Save & Next" }).click();

      await expect(drawer.getByRole("alert")).toContainText("Linear is down");
      await expect(drawer.getByRole("heading", { level: 3 })).toHaveText("X-1 Where should the queue live?");
      await expect(note).toHaveValue("keep it small");
      await drawer.getByRole("button", { name: "Save & Next" }).click();
      await expect(drawer.getByRole("heading", { level: 3 })).toHaveText("X-2 Which key skips a card?");
    });

    /**
     * Proves: Chart in Tab asks for a tab in the session on screen, closes the
     * drawer and lands on the returned tab.
     *
     * Steps:
     * 1. Open the drawer from the pill on `/default/1`.
     * 2. Click `Chart in Tab`.
     * 3. Assert the request named server `default` and session `dev`, the URL is
     *    `/default/2`, and the drawer is gone.
     */
    test("charts a blocker in a new tab", async ({ page }) => {
      const stub = await mockPlan(page);
      const drawer = await openFromPill(page);
      await drawer.getByRole("button", { name: "Chart in Tab" }).click();

      await expect(page).toHaveURL(new RegExp(`/${SERVER}/2$`));
      await expect(drawer).toBeHidden();
      expect(stub.chartBodies).toEqual([{ server: SERVER, session: "dev" }]);
    });

    /**
     * Proves: the address a push notification carries, `/<workspace>?plan=queue`,
     * opens the queue on load.
     *
     * Steps:
     * 1. Mock the plan and open `/default?plan=queue`.
     * 2. Assert the drawer shows the first card and the URL keeps `plan=queue`.
     */
    test("opens from a notification link", async ({ page }) => {
      await mockPlan(page);
      await page.goto(`/${SERVER}?plan=queue`);

      const drawer = page.getByRole("dialog", { name: "Clear Queue" });
      await expect(drawer.getByRole("heading", { level: 3 })).toHaveText("X-1 Where should the queue live?", {
        timeout: 10_000,
      });
      await expect(page).toHaveURL(new RegExp(`/${SERVER}\\?plan=queue$`));
    });

    /**
     * Proves: the palette opens the queue, and offers the drawer's verbs while
     * it is open.
     *
     * Steps:
     * 1. Open `/default/1` and wait for the pill.
     * 2. Run `Plan: Clear queue` from the palette and assert the drawer shows.
     * 3. Run `Plan: Skip blocker` from the palette and assert the second card
     *    shows.
     */
    test("is driven from the palette", async ({ page }) => {
      await mockPlan(page);
      await page.goto(`/${SERVER}/1`);
      await expect(page.getByTestId("plan-pill")).toBeVisible({ timeout: 10_000 });

      await (await openPalette(page)).fill("Plan: Clear queue");
      await page.keyboard.press("Enter");
      const drawer = page.getByRole("dialog", { name: "Clear Queue" });
      const heading = drawer.getByRole("heading", { level: 3 });
      await expect(heading).toHaveText("X-1 Where should the queue live?");

      await (await openPalette(page)).fill("Plan: Skip blocker");
      await page.keyboard.press("Enter");
      await expect(heading).toHaveText("X-2 Which key skips a card?");
    });
  });
}
