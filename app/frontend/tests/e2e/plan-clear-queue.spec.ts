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
import { test, expect, type Locator, type Page } from "@playwright/test";
import { DAEMON, mockPlan, SERVER } from "./_plan-mock";
import { openPalette } from "./_ready";

async function openFromPill(page: Page, count = 3, first = "X-1 Where should the queue live?") {
  await page.goto(`/workspace/${SERVER}`);
  const pill = page.getByTestId("plan-pill");
  await expect(pill).toHaveAccessibleName(`Plan · Needs You (${count})`, { timeout: 10_000 });
  await pill.click();
  const drawer = page.getByRole("dialog", { name: "Clear Queue" });
  await expect(drawer).toBeVisible();
  await expect(drawer.getByRole("heading", { level: 3 })).toHaveText(first);
  return drawer;
}

/** A card takes actions only after a moment on screen. Clicks wait for that by
 *  themselves; key presses and palette entries need this first. */
async function armed(drawer: Locator) {
  await expect(drawer.getByRole("button", { name: "Skip" })).toBeEnabled();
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
     * 3. Click `✓ Finalize & Next` on the second card's recommended option.
     * 4. Type a custom answer on the third card and finalize it.
     * 5. Assert the three recorded answers, the empty state, the URL's
     *    `plan=queue`, and after `Escape` the pill at zero with no `plan` param.
     */
    test("sweeps three blockers from the pill", async ({ page }) => {
      const stub = await mockPlan(page);
      const drawer = await openFromPill(page);
      const heading = drawer.getByRole("heading", { level: 3 });
      await expect(drawer.getByText("1 of 3")).toBeVisible();
      await expect(page).toHaveURL(/plan=queue/);

      await armed(drawer);
      await page.keyboard.press("2");
      await page.keyboard.press("Control+Enter");
      await expect(heading).toHaveText("X-2 Which key skips a card?");
      await drawer.getByRole("button", { name: "✓ Finalize & Next" }).click();
      await expect(heading).toHaveText("X-3 Who signs off the launch?");
      await drawer.getByLabel("Your answer").fill("The launch owner");
      await drawer.getByRole("button", { name: "✓ Finalize & Next" }).click();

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
      await mockPlan(page, { failFirst: "Linear is down" });
      const drawer = await openFromPill(page);
      const note = drawer.getByRole("textbox");
      await note.fill("keep it small");
      await drawer.getByRole("button", { name: "✓ Finalize & Next" }).click();

      await expect(drawer.getByRole("alert")).toContainText("Linear is down");
      await expect(drawer.getByRole("heading", { level: 3 })).toHaveText("X-1 Where should the queue live?");
      await expect(note).toHaveValue("keep it small");
      await drawer.getByRole("button", { name: "✓ Finalize & Next" }).click();
      await expect(drawer.getByRole("heading", { level: 3 })).toHaveText("X-2 Which key skips a card?");
    });

    /**
     * Proves: Chart in Tab asks for a tab, closes the drawer, and resolves onto
     * the Grid tab route `/workspace/<slug>/<tab>`.
     *
     * Steps:
     * 1. Open the drawer from the pill on `/workspace/default`.
     * 2. Click `Chart in Tab`.
     * 3. Assert the request named server `default`, the URL lands on
     *    `/workspace/default/tab_chart`, and the drawer is gone.
     */
    test("charts a blocker in a new tab", async ({ page }) => {
      const stub = await mockPlan(page);
      const drawer = await openFromPill(page);
      await drawer.getByRole("button", { name: "Chart in Tab" }).click();

      await expect(page).toHaveURL(new RegExp(`/workspace/${SERVER}/tab_chart(?:#|$)`));
      await expect(drawer).toBeHidden();
      expect(stub.chartBodies).toHaveLength(1);
      expect(stub.chartBodies[0]).toMatchObject({ server: SERVER });
    });

    /**
     * Proves: the address a push notification carries, `/workspace/<slug>?plan=queue`,
     * opens the queue on load.
     *
     * Steps:
     * 1. Mock the plan and open `/workspace/default?plan=queue`.
     * 2. Assert the drawer shows the first card and the URL keeps `plan=queue`.
     */
    test("opens from a notification link", async ({ page }) => {
      await mockPlan(page);
      await page.goto(`/workspace/${SERVER}?plan=queue`);

      const drawer = page.getByRole("dialog", { name: "Clear Queue" });
      await expect(drawer.getByRole("heading", { level: 3 })).toHaveText("X-1 Where should the queue live?", {
        timeout: 10_000,
      });
      await expect(page).toHaveURL(new RegExp(`/workspace/${SERVER}\\?plan=queue$`));
    });

    /**
     * Proves: the palette opens the queue, and offers the drawer's verbs while
     * it is open.
     *
     * Steps:
     * 1. Open `/workspace/default` and wait for the pill.
     * 2. Run `Plan: Clear queue` from the palette and assert the drawer shows.
     * 3. Run `Plan: Skip blocker` from the palette and assert the second card
     *    shows.
     */
    test("is driven from the palette", async ({ page }) => {
      await mockPlan(page);
      await page.goto(`/workspace/${SERVER}`);
      await expect(page.getByTestId("plan-pill")).toBeVisible({ timeout: 10_000 });

      await (await openPalette(page)).fill("Plan: Clear queue");
      await page.keyboard.press("Enter");
      const drawer = page.getByRole("dialog", { name: "Clear Queue" });
      const heading = drawer.getByRole("heading", { level: 3 });
      await expect(heading).toHaveText("X-1 Where should the queue live?");

      await armed(drawer);
      await (await openPalette(page)).fill("Plan: Skip blocker");
      await page.keyboard.press("Enter");
      await expect(heading).toHaveText("X-2 Which key skips a card?");
    });

    /**
     * Proves: a double click and a held `Ctrl+Enter` answer only the card they
     * started on.
     *
     * Steps:
     * 1. Open the drawer and double click `✓ Finalize & Next`.
     * 2. Assert the second card shows and one answer was recorded.
     * 3. Once the second card takes actions, hold `Ctrl+Enter` with repeats.
     * 4. Assert the third card shows and two answers were recorded.
     */
    test("answers one card per gesture", async ({ page }) => {
      const stub = await mockPlan(page);
      const drawer = await openFromPill(page);
      const heading = drawer.getByRole("heading", { level: 3 });
      await armed(drawer);
      await drawer.getByRole("button", { name: "✓ Finalize & Next" }).dblclick();
      await expect(heading).toHaveText("X-2 Which key skips a card?");
      expect(stub.answers.map((a) => a.key)).toEqual(["X-1"]);

      await armed(drawer);
      await page.keyboard.down("Control");
      for (let held = 0; held < 4; held++) await page.keyboard.down("Enter");
      await page.keyboard.up("Enter");
      await page.keyboard.up("Control");
      await expect(heading).toHaveText("X-3 Who signs off the launch?");
      expect(stub.answers.map((a) => a.key)).toEqual(["X-1", "X-2"]);
    });

    /**
     * Proves: a `stuck_agent` card renders its live pane tail snippet in
     * `CardView`, retries from the drawer, and the palette offers retry and
     * cancel only for such a card, cancel asking for confirmation.
     *
     * Steps:
     * 1. Mock the plan with a stuck agent carrying `pane_tail`, open it,
     *    verify `LIVE PANE TAIL` shows `Body Timeout Error`, and click `Retry`.
     * 2. Assert the move to Ready and that the palette lists no
     *    `Plan: Retry agent` on the decision that follows.
     * 3. Reload with the stuck agent again, run `Plan: Cancel issue` and assert
     *    the confirmation shows before anything is written.
     * 4. Confirm and assert the move to Canceled.
     */
    test("retries and cancels a stuck agent", async ({ page }) => {
      const stub = await mockPlan(page, { stuckFirst: true });
      const stuck = "X-4 The build agent stopped";
      let drawer = await openFromPill(page, 4, stuck);
      await expect(drawer.getByTestId("stuck-pane-tail")).toContainText("Body Timeout Error");
      await drawer.getByRole("button", { name: "↺ Retry → Ready" }).click();
      await expect(drawer.getByRole("heading", { level: 3 })).toHaveText("X-1 Where should the queue live?");
      expect(stub.moves).toEqual([{ key: "X-4", state: "Ready" }]);
      await (await openPalette(page)).fill("Plan: Retry agent");
      await expect(page.getByRole("option", { name: /^Plan: Retry agent$/ })).toHaveCount(0);

      const again = await mockPlan(page, { stuckFirst: true });
      drawer = await openFromPill(page, 4, stuck);
      await armed(drawer);
      await (await openPalette(page)).fill("Plan: Cancel issue");
      await page.keyboard.press("Enter");
      const confirm = drawer.getByRole("group", { name: "Confirm cancel" });
      await expect(confirm).toBeVisible();
      expect(again.moves).toEqual([]);
      await confirm.getByRole("button", { name: "Cancel issue" }).click();
      await expect.poll(() => again.moves).toEqual([{ key: "X-4", state: "Canceled" }]);
    });

    /**
     * Proves: a gate card with an upstream artifact exposes `↗ Preview Artifact`
     * in Clear Queue, pressing `Escape` closes only the preview modal while
     * keeping Clear Queue on the same card, and `Discuss with Operator` closes
     * Clear Queue and opens the Operator compose draft without auto-sending.
     *
     * Steps:
     * 1. Mock the plan with a gate card ahead (`gateFirst: true`) and open the
     *    Clear Queue drawer.
     * 2. Click `↗ Preview Artifact`, assert `artifact-preview-modal` renders
     *    its `<iframe>` above the drawer, and press `Escape`.
     * 3. Assert the preview modal closes while Clear Queue stays open on `G-1`.
     * 4. Click `Discuss with Operator` and assert Clear Queue closes and the
     *    Operator compose target receives the pre-filled unsent draft.
     */
    test("previews gate artifact with Escape layering and hands off Discuss with Operator draft", async ({
      page,
    }) => {
      await mockPlan(page, { gateFirst: true });
      const drawer = await openFromPill(page, 4, "G-1 Approve production rollout?");

      await drawer.getByTestId("clear-queue-preview-artifact-btn").click();
      const previewModal = page.getByTestId("artifact-preview-modal");
      await expect(previewModal).toBeVisible();
      await expect(previewModal.locator("iframe")).toHaveAttribute(
        "src",
        "/api/plans/abc/artifacts/docs/wiki/host-operator-studies.html?repo=hexokit&source=G-0",
      );

      await page.keyboard.press("Escape");
      await expect(previewModal).toBeHidden();
      await expect(drawer).toBeVisible();
      await expect(drawer.getByRole("heading", { level: 3 })).toHaveText(
        "G-1 Approve production rollout?",
      );

      await armed(drawer);
      await drawer.getByRole("button", { name: "Discuss with Operator" }).click();
      await expect(drawer).toBeHidden();
      if (viewport.width >= 1024) {
        const compose = page.getByTestId("quake-terminal-compose-input");
        await expect(compose).toBeVisible();
        await expect(compose).toHaveValue(/Let's discuss G-1/);
      } else {
        await expect(page).toHaveURL(new RegExp(`/workspace/${DAEMON}$`));
      }
    });
  });
}
