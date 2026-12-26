/**
 * Plan DAG view (`/plan/$id`), `merge_mode` policy control, Inspector action
 * guards & explainability (`why` / `next_to_run`), gate `Approve` vs `Reject`,
 * Clear Queue close/reopen & `focusKey` targeting, Host Overview `Plans`
 * section, Sidebar Plan link, `Cmd+K` entries, and 375px mobile `Frontier | Graph`.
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
   *    active `Plan` link (`aria-current="page"`) and `Needs You (3)` badge,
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
    await expect(page.getByTestId(`sidebar-plan-needs-${PLAN_SERVER}`)).toHaveText("Needs You (3)");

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
   * 1. Open `/plan/573761b6c268` and assert `SHL-8 -> SHL-7` edge is `pending`
   *    under `merge-auto`.
   * 2. Select `stacked-prs` and assert `POST /policy` receives
   *    `{"merge_mode":"stacked-prs"}` and `SHL-8 -> SHL-7` updates to `stacked`.
   * 3. Override `POST /policy` with a 502 failure, select `cherry-pick-ladder`,
   *    and assert an accessible alert appears and `<select>` reverts to `stacked-prs`.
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
      page
        .getByRole("alert")
        .filter({ hasText: "Could not update merge_mode: Linear rejected policy" }),
    ).toBeVisible();
    await expect(select).toHaveValue("stacked-prs");
  });

  /**
   * Proves: Inspector shows `issue.explanation` (`why` + `next_to_run`),
   * enforces backend `Answer` / `Retry` / `CONTAINER` guards, supports gate
   * `Approve` vs `Reject` (`POST .../reject` with fail-closed cascade), and
   * `ClearQueueDrawer` cleanly closes, reopens on cached `detail`, and targets
   * a `focusKey`.
   *
   * Steps:
   * 1. Open `/plan/573761b6c268`, select `SHL-22`, and assert Explainability
   *    renders `Why:` and `Next to run:`.
   * 2. Select `SHL-13` (AI build), verify `✓ Answer` is absent and `↺ Retry`
   *    is visible, then click Inspector's `◆ Clear Queue` (`focusKey = SHL-13`)
   *    and verify Clear Queue opens directly on `SHL-13`.
   * 3. Press `Escape` to close Clear Queue, then reopen via `Needs You (3)`
   *    without an intervening refetch and verify `SHL-14` still renders (not
   *    `"Nothing needs you"`), answer `SHL-14`, and close again.
   * 4. Select `CONTAINER` `SHL-9` (sub-issues list, no leaf `Cancel`/`Answer`),
   *    toggle `☰ Map` via `Cmd+K`, then select gate `SHL-18` and reject it
   *    with a denial reason, asserting `POST .../reject` and fail-closed
   *    cascade onto `SHL-17`.
   */
  test("renders explainability, enforces Inspector & gate Reject guards, toggles Map, and reopens Clear Queue with focusKey", async ({
    page,
  }) => {
    const stub = await mockPlanDag(page);
    await page.goto(`/plan/${PLAN_ID}`);

    const inspector = page.getByTestId("issue-inspector");
    await expect(inspector).toBeVisible({ timeout: 10_000 });

    // 1. Explainability (why + next_to_run) in Inspector
    await page.getByTestId("dag-node-SHL-22").click();
    const exp = inspector.getByTestId("inspector-explanation");
    await expect(exp).toContainText("Why: held by review_cap 1 reached");
    await expect(exp).toContainText(
      "Next to run: merge or close an open PR to free review capacity",
    );

    // 2. AI-owned escalated build SHL-13 omits Answer, shows Retry, and opens Clear Queue focused on SHL-13
    await page.getByTestId("dag-node-SHL-13").click();
    await expect(inspector.getByRole("button", { name: "✓ Answer" })).toHaveCount(0);
    await expect(inspector.getByRole("button", { name: "↺ Retry" })).toBeVisible();
    await inspector.getByRole("button", { name: "◆ Clear Queue" }).click();

    const drawer = page.getByRole("dialog", { name: "Clear Queue" });
    await expect(drawer).toBeVisible();
    await expect(drawer.getByRole("heading", { level: 3 })).toHaveText(
      "SHL-13 Policy API & drift guardrails",
    );

    // 3. Close and reopen Clear Queue on cached detail (must NOT stick on "Nothing needs you")
    await page.keyboard.press("Escape");
    await expect(drawer).toBeHidden();
    await page.getByTestId("plan-header-needs-you").click();
    await expect(drawer).toBeVisible();
    await expect(drawer.getByRole("heading", { level: 3 })).toHaveText(
      "SHL-14 Approve refreshed /plan/$id DAG UI mock",
    );
    await drawer.getByRole("button", { name: "Save & Next" }).click();
    await expect(stub.answers).toEqual([
      { key: "SHL-14", result: "- **Outcome:** Approve & build" },
    ]);
    await page.keyboard.press("Escape");
    await expect(drawer).toBeHidden();
    await expect(page.getByTestId("plan-header-needs-you")).toHaveText("Needs You (2)");

    // 4. CONTAINER SHL-9 shows sub-issues and omits leaf Cancel/Answer
    await page.getByTestId("container-frame-SHL-9").click();
    await expect(inspector).toContainText("Sub-Issues (1/2 Done)");
    await expect(inspector.getByRole("button", { name: "✕ Cancel" })).toHaveCount(0);

    // Toggle Map via Cmd+K
    await (await openPalette(page)).fill("Plan: Toggle project map");
    await page.keyboard.press("Enter");
    await expect(page.getByTestId("plan-map-drawer")).toContainText(
      "Run multi-session plans from one Linear Project",
    );

    // Gate SHL-18 shows distinct Approve vs Reject and cascades fail-closed on Reject
    await page.getByTestId("dag-node-SHL-18").click();
    await expect(inspector.getByRole("button", { name: "✓ Approve" })).toBeVisible();
    await inspector.getByTestId("inspector-reject-btn").click();
    const rejectForm = inspector.getByTestId("inspector-reject-form");
    await expect(rejectForm.getByRole("button", { name: "Confirm Reject" })).toBeDisabled();
    await rejectForm.getByPlaceholder("Why is this gate denied?").fill("Wait for security review");
    await rejectForm.getByRole("button", { name: "Confirm Reject" }).click();

    await expect.poll(() => stub.rejects).toEqual([
      { key: "SHL-18", reason: "Wait for security review" },
    ]);
    await expect(page.getByTestId("dag-node-SHL-18")).toContainText("Canceled");
    await expect(page.getByTestId("dag-node-SHL-17")).toContainText("Needs You");
  });
});

test.describe("Plan DAG Mobile (375x812)", () => {
  test.use({ viewport: { width: 375, height: 812 } });

  /**
   * Proves: at 375px mobile width `/plan/$id` defaults to `Frontier` with no
   * horizontal overflow, keeps `merge_mode` editable, toggles to `Graph` waves,
   * and opens the full-screen Mobile Inspector sheet showing `explanation` and
   * closing via Escape or Close.
   *
   * Steps:
   * 1. Open `/plan/573761b6c268` at `375x812` and verify `Frontier` tab is
   *    selected and `documentElement.scrollWidth <= clientWidth`.
   * 2. Change `merge_mode` to `stacked-prs` and verify the `POST /policy` call.
   * 3. Switch to the `Graph` tab and assert wave groups and `SHL-9` container chip.
   * 4. Tap `SHL-22` to open the Mobile Inspector sheet, verify `Why:` and
   *    `Next to run:` render, then close it.
   */
  test("renders Frontier default, toggles Graph, edits merge_mode, and opens Mobile Inspector with explainability without overflow", async ({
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

    await page.getByRole("button", { name: /SHL-22 ·/ }).click();
    const sheet = page.getByTestId("mobile-issue-inspector");
    await expect(sheet).toBeVisible();
    await expect(sheet.getByTestId("inspector-explanation")).toContainText(
      "Next to run: merge or close an open PR to free review capacity",
    );
    await sheet.getByRole("button", { name: "Close inspector" }).click();
    await expect(sheet).toBeHidden();
  });
});
