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
   * `/plan/$id` renders the Plan TopBar heading, cleaned-up Plan Header, the
   * 9-bucket Option A Frontier Strip (grouped into Active/Queued/Terminal with
   * no `CONTAINER` filter chip and single-row fit at 1280px), the `SHL-9`
   * `CONTAINER` frame with live sub-issue progress, and `WAITING_CAPACITY`
   * treatment.
   *
   * Steps:
   * 1. Mock the Plan Machine APIs and open `/` (Host Overview).
   * 2. Verify the `Plans` section shows `Plan to Plan` and click its tile to
   *    navigate to `/plan/573761b6c268`.
   * 3. Assert the TopBar renders `Plan: Plan to Plan`, the top-level `PLANS`
   *    sidebar section shows the compact single-row active item
   *    (`aria-current="page"`) and compact yellow `3` badge (`Plan Needs You
   *    (3)`) while the legacy boxed `sidebar-plan-row-*` is absent, and
   *    `plan-header` shows the clean workspace chip without
   *    `@rk_srv_plan_project` or duplicate `Plan:` heading.
   * 4. Assert the 9 status bucket filter chips render in 3 semantic tiers with
   *    2 dividers, `bucket-chip-CONTAINER` is absent, `plan-capacity-pill` shares
   *    the same row as `All`, `SHL-9` shows `1/2 sub-issues Done`, and `SHL-22`
   *    appears in `WAITING_CAPACITY`.
   */
  test("navigates from Host Overview and renders grouped 9-bucket DAG with CONTAINER and WAITING_CAPACITY", async ({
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
    await expect(page.getByTestId(`sidebar-plan-row-${PLAN_SERVER}`)).toHaveCount(0);
    const sbRow = page.getByTestId(`sidebar-plan-item-${PLAN_ID}`);
    await expect(sbRow.getByRole("link", { name: /Plan to Plan/ })).toHaveAttribute(
      "aria-current",
      "page",
    );
    const needsPill = page.getByTestId(`sidebar-plan-needs-${PLAN_ID}`);
    await expect(needsPill).toHaveText("3");
    await expect(needsPill).toHaveAttribute("aria-label", "Plan Needs You (3)");

    const header = page.getByTestId("plan-header");
    await expect(header).not.toContainText("@rk_srv_plan_project");
    await expect(header.getByRole("heading")).toHaveCount(0);
    await expect(header.getByTestId(`plan-workspace-chip-${PLAN_SERVER}`)).toContainText(
      PLAN_SERVER,
    );

    await expect(page.getByTestId("bucket-chip-CONTAINER")).toHaveCount(0);
    await expect(page.getByTestId("frontier-group-active")).toBeVisible();
    await expect(page.getByTestId("frontier-group-queued")).toBeVisible();
    await expect(page.getByTestId("frontier-group-terminal")).toBeVisible();
    await expect(page.getByTestId("frontier-group-divider")).toHaveCount(2);

    for (const bk of [
      "HITL_ACTIONABLE",
      "AI_RUNNING",
      "IN_REVIEW",
      "AI_READY",
      "WAITING_CAPACITY",
      "BLOCKED",
      "BACKLOG",
      "DONE",
      "CANCELED",
    ]) {
      await expect(page.getByTestId(`bucket-chip-${bk}`)).toBeVisible();
    }

    const allBox = await page
      .getByTestId("frontier-strip")
      .getByRole("button", { name: /^All / })
      .boundingBox();
    const capBox = await page.getByTestId("plan-capacity-pill").boundingBox();
    expect(allBox).not.toBeNull();
    expect(capBox).not.toBeNull();
    expect(Math.abs(capBox!.y - allBox!.y)).toBeLessThan(10);

    await expect(page.getByTestId("container-frame-SHL-9")).toContainText("1/2 sub-issues Done");
    await expect(page.getByTestId("dag-node-SHL-22")).toContainText("Wait Cap");
  });

  /**
   * Proves: collapsing and re-expanding the desktop sidebar on `/plan/$id` keeps
   * `<main>`, `[data-testid="dag-viewport"]`, and `[data-testid="issue-inspector"]`
   * visible with non-zero bounding width and expands `<main>` and the DAG
   * viewport to fill the freed horizontal space.
   *
   * Steps:
   * 1. Open `/plan/573761b6c268` at `1280x800` with the sidebar open and record
   *    the bounding widths of `<main>`, `dag-viewport`, and `issue-inspector`.
   * 2. Click `Toggle navigation` to collapse the sidebar and wait for the
   *    sidebar aside to unmount and the layout transition to settle.
   * 3. Assert `<main>`, `dag-viewport`, and `issue-inspector` remain visible with
   *    non-zero widths and that `<main>` and `dag-viewport` expanded by >150px.
   * 4. Click `Toggle navigation` to re-expand the sidebar and assert all three
   *    remain visible and `<main>` returns to its initial open-sidebar width.
   */
  test("keeps /plan/$id visible and expands to fill freed space when sidebar collapses and re-expands", async ({
    page,
  }) => {
    await page.addInitScript(() => {
      window.localStorage.setItem("hexokit-sidebar-open", "true");
    });
    await mockPlanDag(page);
    await page.goto(`/plan/${PLAN_ID}`);

    const main = page.locator("main");
    const viewport = page.getByTestId("dag-viewport");
    const inspector = page.getByTestId("issue-inspector");
    const sidebar = page.getByRole("complementary", { name: "Sidebar" });

    await expect(sidebar).toBeVisible({ timeout: 10_000 });
    await expect(viewport).toBeVisible();
    await expect(inspector).toBeVisible();

    const openMain = await main.boundingBox();
    const openViewport = await viewport.boundingBox();
    const openInspector = await inspector.boundingBox();
    expect(openMain && openMain.width).toBeGreaterThan(800);
    expect(openViewport && openViewport.width).toBeGreaterThan(400);
    expect(openInspector && openInspector.width).toBeGreaterThan(250);

    await page.getByRole("button", { name: "Toggle navigation" }).click();
    await expect(sidebar).toBeHidden();

    // Wait for Shell's 150ms grid-template-columns collapse transition to complete.
    await expect
      .poll(async () => (await main.boundingBox())?.width ?? 0)
      .toBeGreaterThan(openMain!.width + 150);

    await expect(main).toBeVisible();
    await expect(viewport).toBeVisible();
    await expect(inspector).toBeVisible();

    const collapsedViewport = await viewport.boundingBox();
    const collapsedInspector = await inspector.boundingBox();
    expect(collapsedViewport && collapsedViewport.width).toBeGreaterThan(
      openViewport!.width + 150,
    );
    expect(collapsedInspector && collapsedInspector.width).toBeGreaterThan(250);

    await page.getByRole("button", { name: "Toggle navigation" }).click();
    await expect(sidebar).toBeVisible();

    await expect
      .poll(async () => Math.abs(((await main.boundingBox())?.width ?? 0) - openMain!.width))
      .toBeLessThan(8);
    await expect(viewport).toBeVisible();
    await expect(inspector).toBeVisible();
  });

  /**
   * Proves: when buckets have zero issues, the Option A Frontier Strip folds
   * them behind `+N empty` (`aria-expanded`), keeps a single row with
   * `plan-capacity-pill` at 1280px, reveals them inline in their semantic tiers
   * on click, preserves a selected zero-count chip on collapse, and renders
   * `Needs You (0)` in quiet neutral styling.
   *
   * Steps:
   * 1. Mock a sparse plan with zero issues in `HITL_ACTIONABLE`,
   *    `WAITING_CAPACITY`, `BLOCKED`, `BACKLOG`, and `CANCELED`, and open
   *    `/plan/573761b6c268`.
   * 2. Assert `plan-header-needs-you` renders `Needs You (0)` without green
   *    accent, only Active and Terminal groups render with 1 divider, `+5 empty`
   *    is collapsed, and `plan-capacity-pill` stays on the same row as `All`.
   * 3. Click `+5 empty` and assert Queued group + all zero-count chips appear
   *    with 2 dividers and `aria-expanded="true"`.
   * 4. Select `BLOCKED` and click `Hide empty`, asserting `bucket-chip-BLOCKED`
   *    stays rendered while other zero-count chips hide (`+4 empty`).
   */
  test("folds zero-count buckets behind +N empty, preserves selected empty chip, and tones down Needs You (0)", async ({
    page,
  }) => {
    await mockPlanDag(page, {
      excludeBuckets: [
        "HITL_ACTIONABLE",
        "WAITING_CAPACITY",
        "BLOCKED",
        "BACKLOG",
        "CANCELED",
      ],
    });
    await page.goto(`/plan/${PLAN_ID}`);

    const strip = page.getByTestId("frontier-strip");
    await expect(strip).toBeVisible({ timeout: 10_000 });

    const needsYou = page.getByTestId("plan-header-needs-you");
    await expect(needsYou).toHaveText("Needs You (0)");
    await expect(needsYou).not.toHaveClass(/text-accent-green/);

    await expect(page.getByTestId("frontier-group-active")).toBeVisible();
    await expect(page.getByTestId("frontier-group-queued")).toHaveCount(0);
    await expect(page.getByTestId("frontier-group-terminal")).toBeVisible();
    await expect(page.getByTestId("frontier-group-divider")).toHaveCount(1);
    await expect(page.getByTestId("bucket-chip-CONTAINER")).toHaveCount(0);

    const toggle = page.getByTestId("frontier-empty-toggle");
    await expect(toggle).toHaveText("+5 empty");
    await expect(toggle).toHaveAttribute("aria-expanded", "false");

    const allBox = await strip.getByRole("button", { name: /^All / }).boundingBox();
    const capBox = await page.getByTestId("plan-capacity-pill").boundingBox();
    expect(allBox).not.toBeNull();
    expect(capBox).not.toBeNull();
    expect(Math.abs(capBox!.y - allBox!.y)).toBeLessThan(10);

    await toggle.click();
    await expect(toggle).toHaveText("Hide empty");
    await expect(toggle).toHaveAttribute("aria-expanded", "true");
    await expect(page.getByTestId("frontier-group-queued")).toBeVisible();
    await expect(page.getByTestId("frontier-group-divider")).toHaveCount(2);
    await expect(page.getByTestId("bucket-chip-BLOCKED")).toBeVisible();

    await page.getByTestId("bucket-chip-BLOCKED").click();
    await expect(page.getByTestId("bucket-chip-BLOCKED")).toHaveAttribute("aria-pressed", "true");
    await toggle.click();
    await expect(page.getByTestId("bucket-chip-BLOCKED")).toBeVisible();
    await expect(page.getByTestId("bucket-chip-BACKLOG")).toHaveCount(0);
    await expect(toggle).toHaveText("+4 empty");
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
   * opens Decide-now inline by default without a duplicate `✓ Answer` button,
   * supports `Custom answer` directly, renders `stuck_agent` live pane tail and
   * `↺ Retry → Ready`, tucks secondary/destructive controls into `⋯ More actions`,
   * previews upstream Gate artifacts in `<ArtifactPreviewModal>`, supports gate
   * `✓ Approve Gate → Done` vs `✕ Reject → Canceled` (`POST .../reject` with
   * fail-closed cascade), and `ClearQueueDrawer` cleanly closes, reopens on
   * cached `detail`, and targets a `focusKey`.
   *
   * Steps:
   * 1. Open `/plan/573761b6c268`, verify default-selected `SHL-14` opens Decide-now
   *    inline with `Custom answer` and zero duplicate `✓ Answer` button, then
   *    select `SHL-22` and assert Explainability renders `Why:` and `Next to run:`.
   * 2. Select `SHL-13` (AI build), verify `✓ Answer` is absent, `stuck-pane-tail`
   *    renders `Body Timeout Error` and toggles collapse/expand, `↺ Retry → Ready`
   *    is visible, then open Clear Queue focused on `SHL-13`.
   * 3. Press `Escape` to close Clear Queue, reopen via `Needs You (3)` without
   *    an intervening refetch, select `Approve & build`, and submit via
   *    `✓ Finalize & Next`.
   * 4. Select `CONTAINER` `SHL-9`, open `⋯ More actions` and verify `Cancel issue…`
   *    is absent, toggle `☰ Map` via `Cmd+K`, then select gate `SHL-18`, open
   *    `↗ Preview Artifact` (closing with `Escape`), and reject `SHL-18` with a
   *    denial reason asserting `POST .../reject` and fail-closed cascade onto `SHL-17`.
   */
  test("renders explainability, enforces Inspector & gate Reject guards, toggles Map, and reopens Clear Queue with focusKey", async ({
    page,
  }) => {
    const stub = await mockPlanDag(page);
    await page.goto(`/plan/${PLAN_ID}`);

    const inspector = page.getByTestId("issue-inspector");
    await expect(inspector).toBeVisible({ timeout: 10_000 });

    // 1. Default-selected SHL-14 opens Decide-now inline with Custom answer & no duplicate ✓ Answer
    await expect(inspector.getByTestId("inspector-answer-form")).toBeVisible();
    await expect(inspector.getByRole("button", { name: "✓ Answer" })).toHaveCount(0);
    await expect(inspector.getByRole("button", { name: "Custom answer" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );

    // Explainability (why + next_to_run) in Inspector
    await page.getByTestId("dag-node-SHL-22").click();
    const exp = inspector.getByTestId("inspector-explanation");
    await expect(exp).toContainText("Why: held by review_cap 1 reached");
    await expect(exp).toContainText(
      "Next to run: merge or close an open PR to free review capacity",
    );

    // 2. AI-owned escalated build SHL-13 omits Answer, shows pane tail + Retry, and opens Clear Queue focused on SHL-13
    await page.getByTestId("dag-node-SHL-13").click();
    await expect(inspector.getByRole("button", { name: "✓ Answer" })).toHaveCount(0);
    const tail = inspector.getByTestId("stuck-pane-tail");
    await expect(tail).toContainText("Body Timeout Error");
    await tail.getByRole("button", { name: /Hide tail/ }).click();
    await expect(inspector.getByTestId("stuck-pane-tail-pre")).toHaveCount(0);
    await tail.getByRole("button", { name: /Show tail/ }).click();
    await expect(inspector.getByTestId("stuck-pane-tail-pre")).toContainText("Body Timeout Error");

    await expect(inspector.getByRole("button", { name: "↺ Retry → Ready" })).toBeVisible();
    await inspector.getByRole("button", { name: "Clear Queue" }).click();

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
    await drawer.getByRole("button", { name: "✓ Finalize & Next" }).click();
    await expect(stub.answers).toEqual([
      { key: "SHL-14", result: "- **Outcome:** Approve & build" },
    ]);
    await page.keyboard.press("Escape");
    await expect(drawer).toBeHidden();
    await expect(page.getByTestId("plan-header-needs-you")).toHaveText("Needs You (2)");

    // 4. CONTAINER SHL-9 title bar selects container, shows sub-issues, and omits leaf Cancel in ⋯ More actions
    await page.getByTestId("container-header-SHL-9").click();
    await expect(inspector).toContainText("Sub-Issues (1/2 Done)");
    await inspector.getByTestId("inspector-more-actions-btn").click();
    await expect(
      inspector.getByTestId("inspector-more-menu").getByRole("menuitem", { name: /Cancel issue/ }),
    ).toHaveCount(0);
    await page.keyboard.press("Escape");

    // Toggle Map via Cmd+K
    await (await openPalette(page)).fill("Plan: Toggle project map");
    await page.keyboard.press("Enter");
    await expect(page.getByTestId("plan-map-drawer")).toContainText(
      "Run multi-session plans from one Linear Project",
    );

    // Gate SHL-18 previews upstream artifact, shows Approve Gate → Done vs Reject → Canceled, and cascades fail-closed on Reject
    await page.getByTestId("dag-node-SHL-18").click();
    await expect(inspector.getByRole("button", { name: "✓ Approve Gate → Done" })).toBeVisible();
    await inspector.getByTestId("inspector-preview-artifact-btn").click();
    const previewModal = page.getByTestId("artifact-preview-modal");
    await expect(previewModal).toBeVisible();
    await expect(previewModal.locator("iframe")).toHaveAttribute(
      "src",
      `/api/plans/${PLAN_ID}/artifacts/docs/wiki/host-operator-studies.html?repo=hexokit&source=SHL-6`,
    );
    await page.keyboard.press("Escape");
    await expect(previewModal).toBeHidden();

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

  /**
   * Proves: on an unbound plan (`workspaces: []`), `IssueInspector` disables
   * `Chart in Tab` with an explicit inline explanation, keeps
   * `Discuss with Operator` enabled (switching `/plan/$id` to the embedded
   * `Operator` tab with a pre-filled unsent draft, unbound Wave 0 banner,
   * and `Plan: Plan to Plan` context chip), and `Custom answer` finalizes
   * directly without picking a preset chip.
   *
   * Steps:
   * 1. Mock an unbound plan (`unbound: true`) and open `/plan/573761b6c268`.
   * 2. Verify `◆ Chart in Tab` is disabled and `inspector-unbound-chart-hint`
   *    names workspace binding + Operator availability.
   * 3. Click `Discuss with Operator` and verify `/plan/$id` switches to the
   *    embedded `Operator` tab showing `plan-operator-pane`, the unbound
   *    Wave 0 banner with `Bind workspace`, the `Plan: Plan to Plan` chip,
   *    and a pre-filled unsent draft mentioning `SHL-14`.
   * 4. Switch back to the `DAG` tab, type a custom answer on `SHL-14` without
   *    picking a preset chip, and click `✓ Finalize Decision → Done`.
   */
  test("supports unbound Discuss with Operator draft, disabled Chart in Tab hint, and Custom answer finalization", async ({
    page,
  }) => {
    const stub = await mockPlanDag(page, { unbound: true });
    await page.goto(`/plan/${PLAN_ID}`);

    const inspector = page.getByTestId("issue-inspector");
    await expect(inspector).toBeVisible({ timeout: 10_000 });

    await expect(inspector.getByRole("button", { name: "◆ Chart in Tab" })).toBeDisabled();
    await expect(inspector.getByTestId("inspector-unbound-chart-hint")).toContainText(
      "Bind a workspace to chart in tab — Discuss with Operator works now.",
    );

    await inspector.getByRole("button", { name: "Discuss with Operator" }).click();
    const operatorPane = page.getByTestId("plan-operator-pane");
    await expect(operatorPane).toBeVisible();
    await expect(operatorPane.getByTestId("plan-operator-unbound-banner")).toBeVisible();
    await expect(operatorPane.getByTestId("plan-operator-bind-workspace")).toBeVisible();
    await expect(operatorPane.getByTestId("quake-terminal-context")).toContainText(
      "Plan: Plan to Plan",
    );
    const compose = operatorPane.getByTestId("plan-operator-compose-input");
    await expect(compose).toHaveValue(/Let's discuss SHL-14/);

    await page.getByTestId("plan-view-tabs").getByRole("tab", { name: "DAG" }).click();
    await expect(inspector).toBeVisible();

    await inspector
      .getByPlaceholder("Custom answer or rationale (no chip required)…")
      .fill("Ship Option A directly");
    await inspector.getByRole("button", { name: "✓ Finalize Decision → Done" }).click();
    await expect.poll(() => stub.answers).toEqual([
      { key: "SHL-14", result: "- **Outcome:** Ship Option A directly" },
    ]);
  });

  /**
   * Proves: Host Overview and the top-level collapsible single-row `PLANS`
   * sidebar section discover both bound and unbound plans with priority-ordered
   * compact trailing indicators (`{needsYou}` yellow pill > `!` > `✓` >
   * `{done}/{total}`, zero `(0)` pills), fine-pointer row-hover flyout cards
   * with facts and actions, hover-revealed `Bind ▾` opening a portalled bind
   * popover, `SectionRail` toggling `PLANS`, and `WORK` headers showing only a
   * subtle clickable sibling `◈` badge with boxed `sidebar-plan-row-*` gone.
   *
   * Steps:
   * 1. Mock two workspaces (`default`, `sandbox`), one bound plan with
   *    `needs_you: 3`, one bound zero-waiting plan (`needs_you: 0`, `done: 2`,
   *    `ai_ready: 1`), and one unbound plan (`needs_you: 1`), with `ALL`
   *    workspace scope enabled.
   * 2. Open `/` (Host Overview) and assert `host-plans-section` lists all 3
   *    plans, showing dashed `Unbound` + `Needs You: 1` on the unbound tile
   *    and omitting `Needs You: 0` on the zero-waiting bound tile.
   * 3. Click into `/${PLAN_SERVER}` and verify `PLANS` renders above `BOARDS`
   *    as single ~24px rows (`height <= 32`), `sidebar-plans-total-needs` reads
   *    `4`, `Quiet Plan` renders muted `2/3` progress with no `Needs You` pill,
   *    and `Multi-Host Sync` shows `◇` + compact `1` pill with no
   *    `sidebar-plan-unbound-*` badge.
   * 4. Hover `Quiet Plan` to verify the right-edge flyout card displays
   *    `Plan · Quiet Plan`, `workspace: sandbox · 2/3 done`, and
   *    `Open workspace (sandbox)`, then click `workspace-plan-badge-${PLAN_SERVER}`
   *    to navigate to `/plan/${PLAN_ID}`.
   * 5. Hover `Multi-Host Sync`, verify its unbound flyout card (`Unbound ·
   *    Linear project`), click `Bind workspace…` (close-then-open) to open the
   *    portalled bind popover, assert `+ Create workspace` is visible, bind to
   *    `sandbox`, and verify `POST /bind` + popover close + bound `◈` glyph.
   * 6. Toggle `Toggle Plans section` in `SectionRail` off and back on.
   */
  test("discovers bound and unbound plans in single-row PLANS sidebar with flyout cards, portalled bind popover, and WORK header ◈ badge", async ({
    page,
  }) => {
    await page.addInitScript(() => {
      window.localStorage.setItem("hexokit-sidebar-open", "true");
      window.localStorage.setItem("hexokit-panel-sessions-scope", "all");
    });
    const stub = await mockPlanDag(page, {
      extraServers: ["sandbox"],
      extraPlans: [
        {
          slug_id: "3c8d4e5f6a7b",
          name: "Quiet Plan",
          workspaces: ["sandbox"],
          counts: {
            needs_you: 0,
            ai_ready: 1,
            running: 0,
            in_review: 0,
            waiting_capacity: 0,
            blocked: 0,
            backlog: 0,
            done: 2,
          },
          hitl_quiescent: true,
          plan_complete: false,
        },
        {
          slug_id: "9a4f12e01234",
          name: "Multi-Host Sync",
          workspaces: [],
          counts: {
            needs_you: 1,
            ai_ready: 0,
            running: 0,
            in_review: 0,
            waiting_capacity: 0,
            blocked: 2,
            backlog: 1,
            done: 0,
          },
          hitl_quiescent: true,
          plan_complete: false,
        },
      ],
    });

    await page.goto("/");
    const hostPlans = page.getByTestId("host-plans-section");
    await expect(hostPlans).toBeVisible({ timeout: 10_000 });
    await expect(hostPlans.getByText("3 plans (2 bound, 1 unbound)")).toBeVisible();
    await expect(hostPlans.getByTestId("host-plan-unbound-9a4f12e01234")).toHaveText("Unbound");
    await expect(hostPlans.getByTestId("host-plan-tile-9a4f12e01234")).toContainText(
      "Needs You: 1",
    );
    await expect(hostPlans.getByTestId("host-plan-tile-3c8d4e5f6a7b")).not.toContainText(
      "Needs You:",
    );

    await page.goto(`/${PLAN_SERVER}`);
    const sidebar = page.locator("nav[aria-label='Groups']");
    const boundRow = sidebar.getByTestId(`sidebar-plan-item-${PLAN_ID}`);
    await expect(boundRow).toBeVisible({ timeout: 10_000 });
    await expect(sidebar.getByTestId("sidebar-plans-total-needs")).toHaveText("4");
    await expect(sidebar.getByTestId(`sidebar-plan-needs-${PLAN_ID}`)).toHaveText("3");
    await expect(sidebar.getByTestId("sidebar-plan-needs-3c8d4e5f6a7b")).toHaveCount(0);
    await expect(sidebar.getByTestId("sidebar-plan-progress-3c8d4e5f6a7b")).toHaveText("2/3");
    await expect(sidebar.getByText("Needs You (0)")).toHaveCount(0);
    await expect(sidebar.getByTestId("sidebar-plan-unbound-9a4f12e01234")).toHaveCount(0);

    // Compact single-row geometry (~24px fine, well below the legacy ~50px 2-row block).
    const rowBox = await boundRow.boundingBox();
    expect(rowBox).not.toBeNull();
    expect(rowBox!.height).toBeLessThanOrEqual(32);

    // PLANS appears above BOARDS in DOM order.
    const plansBeforeBoards = await sidebar.evaluate((nav) => {
      const p = nav.querySelector(`[data-testid="sidebar-plan-item-${"573761b6c268"}"]`);
      const b = Array.from(nav.querySelectorAll("button")).find((el) =>
        el.textContent?.includes("Boards"),
      );
      if (!p || !b) return false;
      return Boolean(p.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
    });
    expect(plansBeforeBoards).toBe(true);

    // Hover bound row -> right-edge flyout card with full title, facts, and actions.
    const quietRow = sidebar.getByTestId("sidebar-plan-item-3c8d4e5f6a7b");
    await quietRow.hover();
    const boundCard = page.getByTestId("row-flyout-card");
    await expect(boundCard).toBeVisible();
    await expect(boundCard.getByTestId("popup-title-bar")).toContainText("Plan · Quiet Plan");
    await expect(boundCard.getByTestId("plan-flyout-facts")).toContainText(
      "workspace: sandbox · 2/3 done",
    );
    await expect(boundCard.getByTestId("plan-flyout-open-ws-sandbox")).toBeVisible();

    // Boxed card removed; subtle sibling ◈ badge navigates to bound plan.
    await expect(sidebar.getByTestId(`sidebar-plan-row-${PLAN_SERVER}`)).toHaveCount(0);
    const headerBadge = sidebar.getByTestId(`workspace-plan-badge-${PLAN_SERVER}`);
    await expect(headerBadge).toBeVisible();
    await headerBadge.click();
    await expect(page).toHaveURL(new RegExp(`/plan/${PLAN_ID}$`));

    // Hover unbound row -> flyout card -> Bind workspace… close-then-open -> portalled popover.
    const unboundRow = sidebar.getByTestId("sidebar-plan-item-9a4f12e01234");
    await expect(unboundRow).toContainText("◇");
    await unboundRow.hover();
    const unboundCard = page.getByTestId("row-flyout-card");
    await expect(unboundCard).toBeVisible();
    await expect(unboundCard.getByTestId("plan-flyout-facts")).toContainText(
      "Unbound · Linear project",
    );
    await unboundCard.getByTestId("plan-flyout-bind-action").click();
    await expect(unboundCard).toBeHidden();

    const pop = page.getByTestId("sidebar-plan-bind-popover-9a4f12e01234");
    await expect(pop).toBeVisible();
    await expect(pop.getByTestId("sidebar-plan-create-ws-9a4f12e01234")).toBeVisible();
    await pop.getByRole("button", { name: "Bind existing: sandbox" }).click();

    await expect.poll(() => stub.binds).toEqual([{ slug: "9a4f12e01234", server: "sandbox" }]);
    await expect(pop).toBeHidden();
    await expect(unboundRow).toContainText("◈");

    // SectionRail toggle unmounts and remounts PLANS cleanly.
    const plansToggle = page.getByRole("button", { name: "Toggle Plans section" });
    await plansToggle.click();
    await expect(plansToggle).toHaveAttribute("aria-pressed", "false");
    await expect(sidebar.getByTestId(`sidebar-plan-item-${PLAN_ID}`)).toHaveCount(0);
    await plansToggle.click();
    await expect(plansToggle).toHaveAttribute("aria-pressed", "true");
    await expect(sidebar.getByTestId(`sidebar-plan-item-${PLAN_ID}`)).toBeVisible();
  });

  /**
   * Proves: desktop `/plan/$id` hides unlinked `CANCELED` issues (`SHL-19`) by
   * default behind the `Show canceled (N)` toggle (`aria-pressed`), keeps the
   * Frontier Strip single-row at `1280x800`, auto-reveals via the `Canceled`
   * bucket chip and `Cmd+K` (`Plan: Toggle canceled issues`), falls back
   * Inspector selection on toggle-off, and keeps fail-closed canceled blockers
   * (`SHL-18` after rejection) visible while `Show canceled` is off.
   *
   * Steps:
   * 1. Open `/plan/573761b6c268` at `1280x800` and assert `dag-node-SHL-19` is
   *    hidden while `frontier-show-canceled-toggle` shows `Show canceled (1)`
   *    with `aria-pressed="false"` on the same row as `All` and `plan-capacity-pill`.
   * 2. Toggle `Show canceled (1)` on, assert `dag-node-SHL-19` appears, select
   *    `SHL-19` in the Inspector, then toggle off and assert `dag-node-SHL-19`
   *    disappears and Inspector selection falls back to a visible issue.
   * 3. Click `bucket-chip-CANCELED` to auto-enable `Show canceled`, then invoke
   *    `Plan: Toggle canceled issues` via `Cmd+K` to toggle it back off and
   *    reset `filterBucket` from `CANCELED` to `ALL`.
   * 4. Reject gate `SHL-18` (blocking open `SHL-17`) while `Show canceled` is
   *    off, asserting `dag-node-SHL-18` remains visible fail-closed and the
   *    toggle count updates to `Show canceled (2)`.
   */
  test("hides CANCELED issues by default behind Show canceled toggle across Frontier Strip, Cmd+K, and fail-closed reject", async ({
    page,
  }) => {
    await mockPlanDag(page);
    await page.goto(`/plan/${PLAN_ID}`);

    const toggle = page.getByTestId("frontier-show-canceled-toggle");
    await expect(toggle).toBeVisible({ timeout: 10_000 });
    await expect(toggle).toHaveText("Show canceled (1)");
    await expect(toggle).toHaveAttribute("aria-pressed", "false");
    await expect(page.getByTestId("dag-node-SHL-19")).toHaveCount(0);

    const allBox = await page
      .getByTestId("frontier-strip")
      .getByRole("button", { name: /^All / })
      .boundingBox();
    const capBox = await page.getByTestId("plan-capacity-pill").boundingBox();
    expect(allBox).not.toBeNull();
    expect(capBox).not.toBeNull();
    expect(Math.abs(capBox!.y - allBox!.y)).toBeLessThan(10);

    // Toggle on -> SHL-19 visible; select it -> toggle off -> selection falls back.
    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByTestId("dag-node-SHL-19")).toBeVisible();
    await page.getByTestId("dag-node-SHL-19").click();
    await expect(page.getByTestId("issue-inspector")).toContainText("SHL-19");

    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-pressed", "false");
    await expect(page.getByTestId("dag-node-SHL-19")).toHaveCount(0);
    await expect(page.getByTestId("issue-inspector")).not.toContainText("SHL-19");

    // Clicking the Canceled bucket chip auto-enables Show canceled.
    await page.getByTestId("bucket-chip-CANCELED").click();
    await expect(toggle).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByTestId("bucket-chip-CANCELED")).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByTestId("dag-node-SHL-19")).toBeVisible();

    // Cmd+K Plan: Toggle canceled issues toggles it back off and clears CANCELED filter.
    await (await openPalette(page)).fill("Plan: Toggle canceled issues");
    await page.keyboard.press("Enter");
    await expect(toggle).toHaveAttribute("aria-pressed", "false");
    await expect(page.getByTestId("bucket-chip-CANCELED")).toHaveAttribute("aria-pressed", "false");
    await expect(page.getByTestId("dag-node-SHL-19")).toHaveCount(0);

    // Rejecting gate SHL-18 keeps SHL-18 visible fail-closed while Show canceled is off.
    await page.getByTestId("dag-node-SHL-18").click();
    await page.getByTestId("inspector-reject-btn").click();
    await page.getByPlaceholder("Why is this gate denied?").fill("Blocked by policy review");
    await page.getByRole("button", { name: "Confirm Reject" }).click();
    await expect(page.getByTestId("dag-node-SHL-18")).toContainText("Canceled");
    await expect(toggle).toHaveText("Show canceled (2)");
    await expect(toggle).toHaveAttribute("aria-pressed", "false");
    await expect(page.getByTestId("dag-node-SHL-19")).toHaveCount(0);
  });

  /**
   * Proves: on desktop `/plan/$id` exposes the `DAG | Operator` tablist (and
   * `Plan: Switch to Operator tab` / `Plan: Switch to DAG view` palette actions),
   * renders `PlanOperatorPane` backed by `rk-daemon`'s Host Operator with the
   * dismissible/re-attachable `Plan: Plan to Plan` chip, prefixes sends with the
   * plan envelope when attached, and supports `Tasks | Activity | Cron` with
   * `Current workspace | All` scope filtering.
   *
   * Steps:
   * 1. Mock the bound plan and Host Operator on `rk-daemon`, and open `/plan/$id`.
   * 2. Verify `plan-view-tabs` has `DAG` (selected) and `Operator`.
   * 3. Switch to `Operator` via `Cmd+K` (`Plan: Switch to Operator tab`) and
   *    assert `plan-operator-pane`, `Host Operator (rk-daemon)`, and the
   *    `Plan: Plan to Plan` chip render.
   * 4. Send a message with the chip attached, assert the `[plan: ...]` prefix;
   *    dismiss the chip, send another message, assert unprefixed text; click
   *    `+ Re-attach context` and verify the chip returns.
   * 5. Switch to `Activity`, verify `Current workspace | All` toggle works, and
   *    return to `DAG` via `Cmd+K` (`Plan: Switch to DAG view`).
   */
  test("desktop DAG | Operator tab switches via tabs and palette, sends with Plan chip, and supports scope toggle", async ({
    page,
  }) => {
    const stub = await mockPlanDag(page);
    await page.goto(`/plan/${PLAN_ID}`);

    const viewTabs = page.getByTestId("plan-view-tabs");
    await expect(viewTabs).toBeVisible({ timeout: 10_000 });
    await expect(viewTabs.getByRole("tab", { name: "DAG" })).toHaveAttribute(
      "aria-selected",
      "true",
    );

    const p1 = await openPalette(page);
    await p1.fill("Plan: Switch to Operator tab");
    await page.keyboard.press("Enter");

    const pane = page.getByTestId("plan-operator-pane");
    await expect(pane).toBeVisible();
    await expect(pane).toContainText("Host Operator (rk-daemon)");
    await expect(pane.getByTestId("quake-terminal-context")).toContainText("Plan: Plan to Plan");

    const input = pane.getByTestId("plan-operator-compose-input");
    await input.fill("Check review queue");
    await input.press("Enter");
    await expect.poll(() => stub.sends.length).toBe(1);
    expect(String(stub.sends[0].text)).toContain(
      `[plan: ${PLAN_ID} "Plan to Plan" (workspace: ${PLAN_SERVER})]`,
    );
    expect(String(stub.sends[0].text)).toContain("Check review queue");

    await pane.getByRole("button", { name: "Detach plan context" }).click();
    await expect(pane.getByTestId("quake-terminal-context")).toHaveCount(0);
    await expect(pane.getByTestId("quake-terminal-context-restore")).toHaveText(
      "+ Re-attach context",
    );

    await input.fill("Unscoped ping");
    await input.press("Enter");
    await expect.poll(() => stub.sends.length).toBe(2);
    expect(stub.sends[1].text).toBe("Unscoped ping");

    await pane.getByTestId("quake-terminal-context-restore").click();
    await expect(pane.getByTestId("quake-terminal-context")).toContainText("Plan: Plan to Plan");

    await pane.getByRole("tab", { name: "Activity" }).click();
    await expect(pane.getByTestId("quake-scope-current")).toHaveAttribute("aria-pressed", "true");
    await expect(pane.getByTestId("operator-activity-row")).toHaveCount(1);
    await pane.getByTestId("quake-scope-all").click();
    await expect(pane.getByTestId("quake-scope-all")).toHaveAttribute("aria-pressed", "true");

    const p2 = await openPalette(page);
    await p2.fill("Plan: Switch to DAG view");
    await page.keyboard.press("Enter");
    await expect(page.getByTestId("dag-viewport")).toBeVisible();
  });

  /**
   * Proves: `/plan/$id` deduplicates presented (`/present/...?v=...`) and
   * repo-relative (`docs/wiki/...`) references to the same artifact into a
   * single Preview button in both Issue Inspector and Clear Queue, and lets
   * desktop users drag-resize the right-side Issue Inspector panel with
   * localStorage persistence across reload and double-click reset to 342px.
   *
   * Steps:
   * 1. Open `/plan/573761b6c268` with `duplicateArtifacts: true` and select
   *    gate `SHL-18` whose upstream `## Result` and description repeat the same
   *    HTML file via two `/present/...?v=` URLs and a repo-relative path.
   * 2. Assert `issue-inspector` renders exactly one Preview button (`↗ Preview
   *    Artifact`) pointing at the durable `/api/plans/.../artifacts/...` route,
   *    and verify Clear Queue also renders one Preview button for `SHL-18`.
   * 3. Measure the default Issue Inspector width (`342px`), drag
   *    `issue-inspector-resize-handle` left by `160px`, assert the panel
   *    widens to `~502px` and persists `"hexokit-plan-inspector-width"`.
   * 4. Reload `/plan/573761b6c268` and verify the widened width restores, then
   *    double-click the handle and verify reset to `342px`.
   */
  test("deduplicates artifact preview buttons and persists Issue Inspector resize across reload", async ({
    page,
  }) => {
    await mockPlanDag(page, { duplicateArtifacts: true });
    await page.goto(`/plan/${PLAN_ID}`);

    const inspector = page.getByTestId("issue-inspector");
    await expect(inspector).toBeVisible({ timeout: 10_000 });

    // 1. Select SHL-18 (upstream + description repeat /present/ + repo-relative path)
    await page.getByTestId("dag-node-SHL-18").click();
    const previewBtns = inspector.getByRole("button", { name: /Preview/ });
    await expect(previewBtns).toHaveCount(1);
    await expect(previewBtns.first()).toHaveText("↗ Preview Artifact");

    await previewBtns.first().click();
    const modal = page.getByTestId("artifact-preview-modal");
    await expect(modal).toBeVisible();
    await expect(modal.locator("iframe")).toHaveAttribute(
      "src",
      /\/api\/plans\/573761b6c268\/artifacts\/docs\/wiki\/gr-p1-grid-layout-prototype\.html\?repo=hexokit&source=SHL-6$/,
    );
    await page.keyboard.press("Escape");
    await expect(modal).toBeHidden();

    // 2. Clear Queue renders a single Preview button for SHL-18 too
    await page.getByTestId("plan-header-needs-you").click();
    const drawer = page.getByRole("dialog", { name: "Clear Queue" });
    await expect(drawer).toBeVisible();
    await drawer.getByRole("button", { name: "Skip" }).click();
    await drawer.getByRole("button", { name: "Skip" }).click();
    await expect(drawer.getByRole("heading", { level: 3 })).toContainText("SHL-18");
    const cqPreviewBtns = drawer.getByRole("button", { name: /Preview/ });
    await expect(cqPreviewBtns).toHaveCount(1);
    await expect(cqPreviewBtns.first()).toHaveText("↗ Preview Artifact");
    await page.keyboard.press("Escape");
    await expect(drawer).toBeHidden();

    // 3. Drag the Issue Inspector resize handle left by 160px
    const handle = page.getByTestId("issue-inspector-resize-handle");
    await expect(handle).toBeVisible();
    const initialBox = await inspector.boundingBox();
    expect(initialBox).not.toBeNull();
    expect(Math.round(initialBox!.width)).toBe(342);

    const handleBox = await handle.boundingBox();
    expect(handleBox).not.toBeNull();
    const startX = handleBox!.x + handleBox!.width / 2;
    const startY = handleBox!.y + handleBox!.height / 2;

    await page.mouse.move(startX, startY);
    await page.mouse.down();
    await page.mouse.move(startX - 160, startY, { steps: 8 });
    await page.mouse.up();

    const widenedBox = await inspector.boundingBox();
    expect(widenedBox).not.toBeNull();
    expect(Math.round(widenedBox!.width)).toBeGreaterThanOrEqual(495);
    expect(Math.round(widenedBox!.width)).toBeLessThanOrEqual(510);

    const stored = await page.evaluate(() =>
      window.localStorage.getItem("hexokit-plan-inspector-width"),
    );
    expect(Number(stored)).toBeGreaterThanOrEqual(495);

    // 4. Reload restores persisted width, and double-click resets to 342px
    await page.reload();
    await expect(inspector).toBeVisible({ timeout: 10_000 });
    const restoredBox = await inspector.boundingBox();
    expect(restoredBox).not.toBeNull();
    expect(Math.round(restoredBox!.width)).toBe(Number(stored));

    await page.getByTestId("issue-inspector-resize-handle").dblclick();
    const resetBox = await inspector.boundingBox();
    expect(resetBox).not.toBeNull();
    expect(Math.round(resetBox!.width)).toBe(342);
    const storedAfterReset = await page.evaluate(() =>
      window.localStorage.getItem("hexokit-plan-inspector-width"),
    );
    expect(storedAfterReset).toBe("342");
  });

  /**
   * Proves: desktop `DagCanvas` anchors wheel zoom at the cursor, scales
   * smoothly and gently on small trackpad wheel deltas, anchors `+`/`−` button
   * zoom at the viewport center, allows drag-panning from inside a `CONTAINER`
   * frame body without selecting it, and restricts container selection to its
   * title bar (`container-header-SHL-9`).
   *
   * Steps:
   * 1. Open `/plan/573761b6c268` at `1280x800` and read initial `dag-canvas`
   *    transform `(x, y, scale)` and `dag-viewport` bounds.
   * 2. Move the mouse to an off-origin point inside `dag-viewport` and fire a
   *    small trackpad wheel event (`deltaY = -4`); assert scale increases by
   *    far less than 6% and the world coordinate under the cursor stays pinned.
   * 3. Fire a larger wheel zoom-in (`deltaY = -80`) at the same cursor point
   *    and verify the world coordinate under the cursor remains pinned while
   *    pan shifts away from top-left; click `+` and verify viewport center stays
   *    pinned.
   * 4. Compute an empty interior point inside `container-frame-SHL-9` (below
   *    `container-header-SHL-9` and outside child cards), drag 70px right and
   *    35px down, and verify `dag-canvas` pans without selecting `SHL-9`.
   * 5. Click `container-header-SHL-9` and verify the Issue Inspector opens
   *    `SHL-9` (`Sub-Issues (1/2 Done)`).
   */
  test("anchors wheel/button zoom smoothly and allows dragging from container body while selecting via title bar", async ({
    page,
  }) => {
    await mockPlanDag(page);
    await page.goto(`/plan/${PLAN_ID}`);

    const viewport = page.getByTestId("dag-viewport");
    const canvas = page.getByTestId("dag-canvas");
    const containerFrame = page.getByTestId("container-frame-SHL-9");
    const containerHeader = page.getByTestId("container-header-SHL-9");
    const inspector = page.getByTestId("issue-inspector");
    await expect(containerFrame).toBeVisible({ timeout: 10_000 });

    const readTransform = () =>
      canvas.evaluate((el) => {
        const raw = (el as HTMLElement).style.transform;
        const m = raw.match(/translate\(([-\d.eE]+)px,\s*([-\d.eE]+)px\)\s*scale\(([-\d.eE]+)\)/);
        if (!m) throw new Error(`Unexpected transform: ${raw}`);
        return { x: Number(m[1]), y: Number(m[2]), scale: Number(m[3]) };
      });

    const vpBox = await viewport.boundingBox();
    expect(vpBox).not.toBeNull();

    // 1–2. Small trackpad wheel tick at off-origin cursor keeps world point pinned with gentle scale step
    const before = await readTransform();
    const anchorX = vpBox!.x + vpBox!.width * 0.68;
    const anchorY = vpBox!.y + vpBox!.height * 0.62;
    const mx = anchorX - vpBox!.x;
    const my = anchorY - vpBox!.y;
    const worldBeforeX = (mx - before.x) / before.scale;
    const worldBeforeY = (my - before.y) / before.scale;

    await page.mouse.move(anchorX, anchorY);
    await page.mouse.wheel(0, -4);

    await expect.poll(async () => (await readTransform()).scale).toBeGreaterThan(before.scale);
    const afterSmall = await readTransform();
    expect(afterSmall.scale - before.scale).toBeLessThan(0.015);
    expect(Math.abs((mx - afterSmall.x) / afterSmall.scale - worldBeforeX)).toBeLessThan(0.5);
    expect(Math.abs((my - afterSmall.y) / afterSmall.scale - worldBeforeY)).toBeLessThan(0.5);

    // 3. Larger wheel zoom keeps the same world point pinned and updates pan away from (0,0)
    await page.mouse.wheel(0, -80);
    await expect.poll(async () => (await readTransform()).scale).toBeGreaterThan(afterSmall.scale + 0.04);
    const afterBig = await readTransform();
    expect(Math.abs(afterBig.x - before.x)).toBeGreaterThan(5);
    expect(Math.abs((mx - afterBig.x) / afterBig.scale - worldBeforeX)).toBeLessThan(0.5);
    expect(Math.abs((my - afterBig.y) / afterBig.scale - worldBeforeY)).toBeLessThan(0.5);

    // + zoom button anchors around viewport center
    const cx = vpBox!.width / 2;
    const cy = vpBox!.height / 2;
    const centerWorldX = (cx - afterBig.x) / afterBig.scale;
    const centerWorldY = (cy - afterBig.y) / afterBig.scale;
    await page.getByRole("button", { name: "Zoom in" }).click();
    await expect.poll(async () => (await readTransform()).scale).toBeGreaterThan(afterBig.scale + 0.05);
    const afterBtn = await readTransform();
    expect(Math.abs((cx - afterBtn.x) / afterBtn.scale - centerWorldX)).toBeLessThan(0.5);
    expect(Math.abs((cy - afterBtn.y) / afterBtn.scale - centerWorldY)).toBeLessThan(0.5);

    // 4. Drag inside empty container body pans the canvas without selecting SHL-9
    await page.getByRole("button", { name: "Fit DAG" }).click();
    await page.getByTestId("dag-node-SHL-22").click();
    await expect(inspector).toContainText("SHL-22");

    const frameBox = await containerFrame.boundingBox();
    const headerBox = await containerHeader.boundingBox();
    expect(frameBox).not.toBeNull();
    expect(headerBox).not.toBeNull();

    // Pick a point inside container-frame-SHL-9's bottom interior band (below child cards & header)
    const bodyX = frameBox!.x + frameBox!.width * 0.5;
    const bodyY = frameBox!.y + frameBox!.height - 4;
    expect(bodyY).toBeGreaterThan(headerBox!.y + headerBox!.height);

    const beforeDrag = await readTransform();
    await page.mouse.move(bodyX, bodyY);
    await page.mouse.down();
    await page.mouse.move(bodyX + 70, bodyY + 35, { steps: 6 });
    await page.mouse.up();

    const afterDrag = await readTransform();
    expect(Math.abs(afterDrag.x - (beforeDrag.x + 70))).toBeLessThan(3);
    expect(Math.abs(afterDrag.y - (beforeDrag.y + 35))).toBeLessThan(3);
    // Inspector remains on SHL-22 — dragging container body did NOT select SHL-9
    await expect(inspector).toContainText("SHL-22");
    await expect(inspector).not.toContainText("Sub-Issues (1/2 Done)");

    // 5. Clicking the container title bar selects SHL-9
    await containerHeader.click();
    await expect(inspector).toContainText("Sub-Issues (1/2 Done)");
  });

  /**
   * Proves: when Linear is rate-limited and the backend serves stale-while-error
   * cached data (`stale: true`), the desktop sidebar keeps the plan title and
   * Needs You pill intact with a non-fatal stale indicator (never a red `!`),
   * and `/plan/$id` renders the full DAG alongside a non-fatal `Cached · rate-limited` badge.
   *
   * Steps:
   * 1. Stub `/api/plans` and `/api/plans/573761b6c268` with `stale: true`.
   * 2. Navigate to `/plan/573761b6c268` at `1280x800`.
   * 3. Assert the sidebar row renders `sidebar-plan-stale-573761b6c268` and
   *    `sidebar-plan-needs-573761b6c268` with zero `sidebar-plan-error-573761b6c268`.
   * 4. Assert `/plan/$id` renders `plan-stale-badge` (`Cached · rate-limited`)
   *    and keeps `dag-canvas` visible and interactive.
   */
  test("shows non-fatal stale indicator in sidebar and /plan/$id on rate limit without breaking DAG", async ({
    page,
  }) => {
    await mockPlanDag(page, { stale: true });
    await page.goto(`/plan/${PLAN_ID}`);

    await expect(page.getByTestId(`sidebar-plan-item-${PLAN_ID}`)).toContainText("Plan to Plan");
    await expect(page.getByTestId(`sidebar-plan-stale-${PLAN_ID}`)).toBeVisible();
    await expect(page.getByTestId(`sidebar-plan-needs-${PLAN_ID}`)).toBeVisible();
    await expect(page.getByTestId(`sidebar-plan-error-${PLAN_ID}`)).toHaveCount(0);

    const badge = page.getByTestId("plan-stale-badge");
    await expect(badge).toBeVisible();
    await expect(badge).toContainText("Cached · rate-limited");
    await expect(page.getByTestId("dag-canvas")).toBeVisible();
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

  /**
   * Proves: at 375px mobile width, the Mobile Inspector renders default-open
   * Decide-now (`Custom answer` + `✓ Finalize Decision → Done`), `⋯ More actions`
   * overflow, `stuck_agent` live pane tail, and `<ArtifactPreviewModal>` with
   * zero horizontal overflow.
   *
   * Steps:
   * 1. Open `/plan/573761b6c268` at `375x812` and tap `SHL-18` (gate) to open
   *    the Mobile Inspector sheet.
   * 2. Verify `↗ Preview Artifact` opens `<ArtifactPreviewModal>` cleanly and
   *    closing it leaves the Mobile Inspector open with zero horizontal overflow.
   * 3. Close the sheet, tap `SHL-13` (`stuck_agent`), verify `LIVE PANE TAIL`
   *    and `⋯ More actions` render without horizontal overflow.
   */
  test("supports Gate Artifact Preview, stuck pane tail, and More actions inside 375px Mobile Inspector without overflow", async ({
    page,
  }) => {
    await mockPlanDag(page);
    await page.goto(`/plan/${PLAN_ID}`);

    await expect(page.getByTestId("mobile-plan-view")).toBeVisible({ timeout: 10_000 });
    await page.getByRole("button", { name: /SHL-18 ·/ }).click();
    const sheet = page.getByTestId("mobile-issue-inspector");
    await expect(sheet).toBeVisible();

    await sheet.getByTestId("inspector-preview-artifact-btn").click();
    const previewModal = page.getByTestId("artifact-preview-modal");
    await expect(previewModal).toBeVisible();
    await previewModal.getByRole("button", { name: "Close preview" }).click();
    await expect(previewModal).toBeHidden();
    await expect(sheet).toBeVisible();

    await sheet.getByRole("button", { name: "Close inspector" }).click();
    await page.getByRole("button", { name: /SHL-13 ·/ }).click();
    await expect(sheet.getByTestId("stuck-pane-tail")).toContainText("Body Timeout Error");
    await sheet.getByTestId("inspector-more-actions-btn").click();
    await expect(sheet.getByTestId("inspector-more-menu")).toBeVisible();

    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth > document.documentElement.clientWidth,
    );
    expect(overflow).toBe(false);
  });

  test.describe("Mobile PLANS drawer & WORK header badge (375px, coarse)", () => {
    test.use({ hasTouch: true, viewport: { width: 375, height: 812 } });

    /**
     * Proves: on 375px coarse-pointer viewports, the mobile drawer renders
     * the single-row `PLANS` section (bound + unbound with always-reachable
     * `Bind ▾` and compact `{needsYou}` pills), opens the portalled bind
     * popover without clipping or horizontal overflow, and places the `WORK`
     * header `◈` badge clear of the 56px `status-rail`.
     *
     * Steps:
     * 1. Enable `ALL` scope and mock two workspaces (`default`, `sandbox`), one
     *    bound plan (`PLAN_ID`, `needs_you: 3`), and one unbound plan
     *    (`9a4f12e01234`, `needs_you: 1`).
     * 2. Open `/${PLAN_SERVER}` at `375x812` with touch enabled and open the
     *    navigation drawer.
     * 3. Assert `sidebar-plan-item-${PLAN_ID}`, `sidebar-plan-item-9a4f12e01234`
     *    (with `◇` and always-visible `Bind ▾` trigger), and
     *    `workspace-plan-badge-${PLAN_SERVER}` are visible, while
     *    `sidebar-plan-unbound-9a4f12e01234` and `sidebar-plan-row-${PLAN_SERVER}`
     *    are absent.
     * 4. Verify `workspace-plan-badge-${PLAN_SERVER}` sits to the left of the
     *    56px `status-rail` without overlap, tap `Bind ▾`, and verify the
     *    portalled popover is visible within the viewport with zero horizontal
     *    page overflow.
     */
    test("renders single-row PLANS, portalled Bind popover, and WORK header ◈ badge cleanly in 375px drawer", async ({
      page,
    }) => {
      await page.addInitScript(() => {
        window.localStorage.setItem("hexokit-panel-sessions-scope", "all");
      });
      await mockPlanDag(page, {
        extraServers: ["sandbox"],
        extraPlans: [
          {
            slug_id: "9a4f12e01234",
            name: "Multi-Host Sync",
            workspaces: [],
            counts: {
              needs_you: 1,
              ai_ready: 0,
              running: 0,
              in_review: 0,
              waiting_capacity: 0,
              blocked: 1,
              backlog: 0,
              done: 0,
            },
            hitl_quiescent: true,
            plan_complete: false,
          },
        ],
      });

      await page.goto(`/${PLAN_SERVER}`);
      await page.getByRole("button", { name: "Toggle navigation" }).click();
      const drawer = page.getByRole("dialog");
      await expect(drawer).toBeVisible({ timeout: 10_000 });

      await expect(drawer.getByTestId(`sidebar-plan-item-${PLAN_ID}`)).toBeVisible();
      const unboundRow = drawer.getByTestId("sidebar-plan-item-9a4f12e01234");
      await expect(unboundRow).toBeVisible();
      await expect(unboundRow).toContainText("◇");
      await expect(drawer.getByTestId("sidebar-plan-unbound-9a4f12e01234")).toHaveCount(0);
      await expect(drawer.getByTestId(`sidebar-plan-row-${PLAN_SERVER}`)).toHaveCount(0);

      const badge = drawer.getByTestId(`workspace-plan-badge-${PLAN_SERVER}`);
      await expect(badge).toBeVisible();
      const badgeBox = await badge.boundingBox();
      const railBox = await drawer
        .locator(`[data-server="${PLAN_SERVER}"] [data-testid="status-rail"]`)
        .boundingBox();
      expect(badgeBox).not.toBeNull();
      expect(railBox).not.toBeNull();
      expect(badgeBox!.x + badgeBox!.width).toBeLessThanOrEqual(railBox!.x + 1);

      const bindBtn = drawer.getByTestId("sidebar-plan-bind-9a4f12e01234");
      await expect(bindBtn).toBeVisible();
      await bindBtn.click();
      const pop = page.getByTestId("sidebar-plan-bind-popover-9a4f12e01234");
      await expect(pop).toBeVisible();
      const popBox = await pop.boundingBox();
      expect(popBox).not.toBeNull();
      expect(popBox!.x).toBeGreaterThanOrEqual(0);
      expect(popBox!.x + popBox!.width).toBeLessThanOrEqual(375);

      const overflow = await page.evaluate(
        () => document.documentElement.scrollWidth > document.documentElement.clientWidth,
      );
      expect(overflow).toBe(false);
    });
  });

  /**
   * Proves: at `375x812` mobile viewport, `MobilePlanView` mirrors the
   * `Show canceled (N)` toggle (`aria-pressed`), hides unlinked `CANCELED`
   * issues (`SHL-19`) by default across both `Frontier` and `Graph` tabs,
   * reveals them on toggle, and maintains zero horizontal page overflow.
   *
   * Steps:
   * 1. Open `/plan/573761b6c268` at `375x812` and assert
   *    `mobile-show-canceled-toggle` shows `Show canceled (1)` with
   *    `aria-pressed="false"` while `SHL-19` is hidden in `Frontier`.
   * 2. Tap `mobile-show-canceled-toggle` and assert `aria-pressed="true"` and
   *    `SHL-19` becomes visible in `Frontier`.
   * 3. Switch to `Graph`, assert `SHL-19` is visible, then toggle off and
   *    assert `SHL-19` disappears with zero horizontal overflow.
   */
  test("mirrors Show canceled (N) toggle across 375px Frontier and Graph without overflow", async ({
    page,
  }) => {
    await mockPlanDag(page);
    await page.goto(`/plan/${PLAN_ID}`);

    const mobileView = page.getByTestId("mobile-plan-view");
    await expect(mobileView).toBeVisible({ timeout: 10_000 });
    const mobileToggle = mobileView.getByTestId("mobile-show-canceled-toggle");
    await expect(mobileToggle).toHaveText("Show canceled (1)");
    await expect(mobileToggle).toHaveAttribute("aria-pressed", "false");
    await expect(mobileView.getByRole("button", { name: /SHL-19/ })).toHaveCount(0);

    await mobileToggle.click();
    await expect(mobileToggle).toHaveAttribute("aria-pressed", "true");
    await expect(mobileView.getByRole("button", { name: /SHL-19/ })).toBeVisible();

    await page.getByRole("tab", { name: "Graph" }).click();
    await expect(mobileView.getByRole("button", { name: /SHL-19 ·/ })).toBeVisible();

    await mobileToggle.click();
    await expect(mobileToggle).toHaveAttribute("aria-pressed", "false");
    await expect(mobileView.getByRole("button", { name: /SHL-19 ·/ })).toHaveCount(0);

    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth > document.documentElement.clientWidth,
    );
    expect(overflow).toBe(false);
  });

  /**
   * Proves: at `375x812` mobile viewport, `/plan/$id` exposes the
   * `Frontier | Graph | Operator` tablist, embeds `PlanOperatorPane` with the
   * `Plan: Plan to Plan` context chip (and unbound Wave 0 banner when unbound),
   * and maintains zero horizontal page overflow.
   *
   * Steps:
   * 1. Mock an unbound plan and open `/plan/$id` at `375x812`.
   * 2. Verify `Frontier`, `Graph`, and `Operator` tabs are rendered.
   * 3. Tap `Operator`, assert `plan-operator-pane`, the unbound Wave 0 banner,
   *    and the `Plan: Plan to Plan` context chip are visible.
   * 4. Verify `document.documentElement.scrollWidth <= clientWidth`.
   */
  test("renders Frontier | Graph | Operator at 375px with embedded unbound Operator pane and zero overflow", async ({
    page,
  }) => {
    await mockPlanDag(page, { unbound: true });
    await page.goto(`/plan/${PLAN_ID}`);

    const mobileView = page.getByTestId("mobile-plan-view");
    await expect(mobileView).toBeVisible({ timeout: 10_000 });
    await expect(mobileView.getByRole("tab", { name: "Frontier" })).toBeVisible();
    await expect(mobileView.getByRole("tab", { name: "Graph" })).toBeVisible();
    await expect(mobileView.getByRole("tab", { name: "Operator" })).toBeVisible();

    await mobileView.getByRole("tab", { name: "Operator" }).click();
    const pane = mobileView.getByTestId("plan-operator-pane");
    await expect(pane).toBeVisible();
    await expect(pane.getByTestId("plan-operator-unbound-banner")).toBeVisible();
    await expect(pane.getByTestId("quake-terminal-context")).toContainText("Plan: Plan to Plan");

    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth > document.documentElement.clientWidth,
    );
    expect(overflow).toBe(false);
  });

  /**
   * Proves: at `375x812` mobile viewport, `/plan/$id` deduplicates presented
   * and repo-relative artifact references into a single Preview button inside
   * the Mobile Inspector sheet and does not mount the desktop resize handle.
   *
   * Steps:
   * 1. Open `/plan/573761b6c268` with `duplicateArtifacts: true` at `375x812`.
   * 2. Assert `issue-inspector-resize-handle` is absent on mobile.
   * 3. Tap `SHL-18` to open the Mobile Inspector sheet and assert it renders a
   *    single `↗ Preview Artifact` button with zero horizontal overflow.
   */
  test("deduplicates artifact preview buttons on 375px mobile and omits resize handle", async ({
    page,
  }) => {
    await mockPlanDag(page, { duplicateArtifacts: true });
    await page.goto(`/plan/${PLAN_ID}`);

    const mobileView = page.getByTestId("mobile-plan-view");
    await expect(mobileView).toBeVisible({ timeout: 10_000 });
    await expect(page.getByTestId("issue-inspector-resize-handle")).toHaveCount(0);

    await mobileView.getByRole("button", { name: /SHL-18/ }).first().click();
    const sheet = page.getByTestId("mobile-issue-inspector");
    await expect(sheet).toBeVisible();
    const previewBtns = sheet.getByRole("button", { name: /Preview/ });
    await expect(previewBtns).toHaveCount(1);
    await expect(previewBtns.first()).toHaveText("↗ Preview Artifact");

    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth > document.documentElement.clientWidth,
    );
    expect(overflow).toBe(false);
  });

  /**
   * Proves: at `375x812` mobile viewport, stale-while-error responses render
   * the non-fatal `mobile-plan-stale-badge` while keeping Frontier usable with
   * zero horizontal overflow.
   *
   * Steps:
   * 1. Stub `/api/plans` and `/api/plans/573761b6c268` with `stale: true`.
   * 2. Navigate to `/plan/573761b6c268` at `375x812`.
   * 3. Assert `mobile-plan-stale-badge` shows `Cached · rate-limited` and
   *    `document.documentElement.scrollWidth <= clientWidth`.
   */
  test("shows non-fatal stale badge on 375px mobile with zero overflow", async ({ page }) => {
    await mockPlanDag(page, { stale: true });
    await page.goto(`/plan/${PLAN_ID}`);

    const mobileView = page.getByTestId("mobile-plan-view");
    await expect(mobileView).toBeVisible({ timeout: 10_000 });
    await expect(mobileView.getByTestId("mobile-plan-stale-badge")).toContainText(
      "Cached · rate-limited",
    );

    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth > document.documentElement.clientWidth,
    );
    expect(overflow).toBe(false);
  });
});
