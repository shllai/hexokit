/**
 * Plan DAG view (`/plan/$id`), `merge_mode` policy control, Inspector action
 * guards, Clear Queue drawer integration, Host Overview `Plans` section,
 * Sidebar Plan link, `Cmd+K` entries, and 375px mobile `Frontier | Graph`.
 *
 * Shared setup: `mockPlanDag` (`_plan-dag-mock.ts`) stubs `/api/servers`,
 * `/api/plans*`, `/api/windows/*\/select*`, `/ws/terminals`, and `/ws/state`
 * per test so no live Linear API key or external workspace is required while
 * running against the real throwaway rig SPA.
 */
import { expect, test } from "@playwright/test";
import { mockPlanDag, PLAN_ID, PLAN_SERVER } from "./_plan-dag-mock";
import { openPalette } from "./_ready";

test.describe("Plan DAG Desktop (1280x800)", () => {
  test.use({ viewport: { width: 1280, height: 800 } });

  /**
   * Proves: Host Overview and Sidebar expose navigation into `/plan/$id`, and
   * `/plan/$id` renders the Plan TopBar heading, all 10 Plan Machine bucket
   * chips, the `SHL-9` `CONTAINER` frame with live sub-issue progress, and
   * `WAITING_CAPACITY` treatment.
   *
   * Steps:
   * 1. Mock the Plan Machine APIs and open `/` (Host Overview).
   * 2. Verify the `Plans` section shows `Plan to Plan` and click its tile to
   *    navigate to `/plan/573761b6c268`.
   * 3. Assert the TopBar renders `Plan: Plan to Plan`, the Sidebar shows the
   *    active `Plan` link (`aria-current="page"`) and `Needs You (2)` badge,
   *    all 10 bucket filter chips render, `SHL-9` shows `1/2 sub-issues Done`,
   *    and `SHL-22` appears in `WAITING_CAPACITY`.
   */
  test("navigates from Host Overview and renders 10-bucket DAG with CONTAINER and WAITING_CAPACITY", async ({
    page,
  }) => {
    await mockPlanDag(page);
    await page.goto("/");

    const plansSection = page.getByTestId("host-plans-section");
    await expect(plansSection).toBeVisible({ timeout: 10_000 });
    await expect(plansSection.getByText("◈ Plan to Plan")).toBeVisible();

    await page.getByTestId(`host-plan-tile-${PLAN_ID}`).click();
    await expect(page).toHaveURL(new RegExp(`/plan/${PLAN_ID}$`));

    await expect(page.getByRole("group", { name: "Plan Plan to Plan" })).toBeVisible();
    const sbRow = page.getByTestId(`sidebar-plan-row-${PLAN_SERVER}`);
    await expect(sbRow.getByRole("link", { name: /Plan to Plan/ })).toHaveAttribute(
      "aria-current",
      "page",
    );
    await expect(page.getByTestId(`sidebar-plan-needs-${PLAN_SERVER}`)).toHaveText("Needs You (2)");

    for (const bk of [
      "HITL_ACTIONABLE",
      "AI_READY",
      "AI_RUNNING",
      "IN_REVIEW",
      "WAITING_CAPACITY",
      "BLOCKED",
      "CONTAINER",
      "BACKLOG",
      "DONE",
      "CANCELED",
    ]) {
      await expect(page.getByTestId(`bucket-chip-${bk}`)).toBeVisible();
    }

    await expect(page.getByTestId("container-frame-SHL-9")).toContainText("1/2 sub-issues Done");
    await expect(page.getByTestId("dag-node-SHL-22")).toContainText("Wait Cap");
  });

  /**
   * Proves: changing the `merge_mode` `<select>` posts `POST /api/plans/{id}/policy`,
   * switches same-repo `In Review` build edge `SHL-8 -> SHL-7` from pending to
   * cyan dashed stacked, and reverts with an alert if the POST fails.
   *
   * Steps:
   * 1. Open `/plan/573761b6c268` with `failPolicy` primed for the second write.
   * 2. Assert `SHL-8 -> SHL-7` edge is `pending` under `merge-auto`.
   * 3. Select `stacked-prs` and assert `POST /policy` receives
   *    `{"merge_mode":"stacked-prs"}` and `SHL-8 -> SHL-7` updates to `stacked`.
   * 4. Select `cherry-pick-ladder` (mocked 502) and assert an accessible alert
   *    appears and the `<select>` reverts to `stacked-prs`.
   */
  test("mutates merge_mode via POST /policy, updates stacked edge, and reverts on failure", async ({
    page,
  }) => {
    const stub = await mockPlanDag(page);
    await page.goto(`/plan/${PLAN_ID}`);

    const select = page.getByLabel("merge_mode policy selector");
    await expect(select).toHaveValue("merge-auto", { timeout: 10_000 });
    await expect(page.locator('[data-edge-id="SHL-8->SHL-7"]')).toHaveAttribute(
      "data-edge-status",
      "pending",
    );

    await select.selectOption("stacked-prs");
    await expect(page.locator('[data-edge-id="SHL-8->SHL-7"]')).toHaveAttribute(
      "data-edge-status",
      "stacked",
    );
    expect(stub.policyPatches).toEqual([{ merge_mode: "stacked-prs" }]);

    // Verify revert when POST /policy fails.
    await page.unroute(`**/api/plans/${PLAN_ID}/policy`);
    await page.route(`**/api/plans/${PLAN_ID}/policy`, (route) =>
      route.fulfill({ status: 502, json: { error: "Linear rejected policy" } }),
    );
    await select.selectOption("cherry-pick-ladder");
    await expect(
      page.getByRole("alert").filter({ hasText: "Could not update merge_mode: Linear rejected policy" }),
    ).toBeVisible();
    await expect(select).toHaveValue("stacked-prs");
  });

  /**
   * Proves: the Inspector enforces backend `Answer` / `Retry` / `CONTAINER`
   * guards, the Map drawer toggles `Project.content`, Clear Queue opens from
   * `Needs You (N)` and sweeps a blocker, and `Cmd+K` exposes `/plan/$id` actions.
   *
   * Steps:
   * 1. Open `/plan/573761b6c268` and verify `SHL-13` (AI build) has no `✓ Answer`
   *    button while showing `↺ Retry`.
   * 2. Select `CONTAINER` `SHL-9` and verify its sub-issues list appears with no
   *    `✓ Answer` or `✕ Cancel` controls.
   * 3. Toggle `☰ Map` via `Cmd+K` (`Plan: Toggle project map`) and assert the
   *    Map drawer renders `Project.content`.
   * 4. Click `Needs You (2)`, answer `SHL-14` inside Clear Queue, and assert
   *    the recorded answer and updated counter.
   */
  test("enforces Inspector guards, toggles Map via Cmd+K, and integrates Clear Queue", async ({
    page,
  }) => {
    const stub = await mockPlanDag(page);
    await page.goto(`/plan/${PLAN_ID}`);

    const inspector = page.getByTestId("issue-inspector");
    await expect(inspector).toBeVisible({ timeout: 10_000 });

    // AI-owned escalated build SHL-13 omits Answer, shows Retry
    await page.getByTestId("dag-node-SHL-13").click();
    await expect(inspector.getByRole("button", { name: "✓ Answer" })).toHaveCount(0);
    await expect(inspector.getByRole("button", { name: "↺ Retry" })).toBeVisible();

    // CONTAINER SHL-9 shows sub-issues and omits leaf Cancel/Answer
    await page.getByTestId("container-frame-SHL-9").click();
    await expect(inspector).toContainText("Sub-Issues (1/2 Done)");
    await expect(inspector.getByRole("button", { name: "✕ Cancel" })).toHaveCount(0);

    // Toggle Map via Cmd+K
    await (await openPalette(page)).fill("Plan: Toggle project map");
    await page.keyboard.press("Enter");
    await expect(page.getByTestId("plan-map-drawer")).toContainText(
      "Run multi-session plans from one Linear Project",
    );

    // Sweep SHL-14 via Clear Queue drawer
    await page.getByTestId("plan-header-needs-you").click();
    const drawer = page.getByRole("dialog", { name: "Clear Queue" });
    await expect(drawer).toBeVisible();
    await expect(drawer.getByRole("heading", { level: 3 })).toHaveText(
      "SHL-14 Approve refreshed /plan/$id DAG UI mock",
    );
    await drawer.getByRole("button", { name: "Save & Next" }).click();
    await expect(stub.answers).toEqual([
      { key: "SHL-14", result: "- **Outcome:** Approve & build" },
    ]);
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("plan-header-needs-you")).toHaveText("Needs You (1)");
  });
});

test.describe("Plan DAG Mobile (375x812)", () => {
  test.use({ viewport: { width: 375, height: 812 } });

  /**
   * Proves: at 375px mobile width `/plan/$id` defaults to `Frontier` with no
   * horizontal overflow, keeps `merge_mode` editable, toggles to `Graph` waves,
   * and opens the full-screen Mobile Inspector sheet on node tap.
   *
   * Steps:
   * 1. Open `/plan/573761b6c268` at `375x812` and verify `Frontier` tab is
   *    selected and `documentElement.scrollWidth <= clientWidth`.
   * 2. Change `merge_mode` to `stacked-prs` and verify the `POST /policy` call.
   * 3. Switch to the `Graph` tab and assert wave groups and `SHL-9` container chip.
   * 4. Tap `SHL-14` to open the Mobile Inspector sheet, then close it.
   */
  test("renders Frontier default, toggles Graph, edits merge_mode, and opens Mobile Inspector without overflow", async ({
    page,
  }) => {
    const stub = await mockPlanDag(page);
    await page.goto(`/plan/${PLAN_ID}`);

    const mobileView = page.getByTestId("mobile-plan-view");
    await expect(mobileView).toBeVisible({ timeout: 10_000 });
    await expect(page.getByRole("tab", { name: "Frontier" })).toHaveAttribute(
      "aria-selected",
      "true",
    );

    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth > document.documentElement.clientWidth,
    );
    expect(overflow).toBe(false);

    await mobileView.getByLabel("merge_mode policy selector").selectOption("stacked-prs");
    await expect.poll(() => stub.policyPatches.length).toBe(1);

    await page.getByRole("tab", { name: "Graph" }).click();
    await expect(page.getByTestId("mobile-graph-waves")).toBeVisible();
    await expect(page.getByText(/▭ SHL-9/)).toBeVisible();

    await page.getByRole("button", { name: /SHL-14 ·/ }).click();
    const sheet = page.getByTestId("mobile-issue-inspector");
    await expect(sheet).toBeVisible();
    await sheet.getByRole("button", { name: "Close inspector" }).click();
    await expect(sheet).toBeHidden();
  });
});
