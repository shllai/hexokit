/**
 * Demo: Pure-HexoMux Grid workflow (desktop + mobile) — fresh start on `/`
 * Host Health (`hexomuxd` primary, `tmux` optional) -> create Grid workspace
 * via UI -> live `<GridTerminal>` over `hexomuxd` -> mixed surfaces (Terminal
 * + Webview loopback stub) -> Plan DAG (`/plan/$id`) -> `Chart in Tab` ->
 * pure HexoMux Grid workspace tab (`just demo grid-pure-hexomux`).
 *
 * Shared setup:
 * - `beforeAll` / `afterAll` run a spec-owned loopback HTTP stub for the
 *   `GridWebviewSurface` iframe.
 * - `beforeEach` / `afterEach` clear all Grid workspaces via `/api/grid/*`
 *   so recordings start cleanly and leave zero orphaned `hexomuxd` daemons.
 */
import { beat, expect, test } from "./_demo";
import {
  PURE_PLAN_ID,
  cleanGridWorkspaces,
  mockPureHexomuxPlans,
  startWebviewStub,
} from "../e2e/_pure-hexomux-plan-mock";

let stub: Awaited<ReturnType<typeof startWebviewStub>>;

test.beforeAll(async () => {
  stub = await startWebviewStub();
});

test.afterAll(async () => {
  await stub.close();
});

test.beforeEach(async ({ request }) => {
  await cleanGridWorkspaces(request);
});

test.afterEach(async ({ request }) => {
  await cleanGridWorkspaces(request);
});

test("pure HexoMux flow: Host Health -> Grid workspace -> mixed surfaces -> Plan DAG -> Chart in Tab", async ({
  page,
  request,
}, testInfo) => {
  const isMobileProject = testInfo.project.name === "mobile";
  const slug = isMobileProject ? "pure-mobile" : "pure-desktop";
  const { chartedKeys } = await mockPureHexomuxPlans(page, slug);

  // 1. Fresh start at / -> Host Health
  await page.goto("/");
  const healthZone = page.getByRole("region", { name: "Host health" });
  await expect(healthZone).toBeVisible({ timeout: 10_000 });
  await expect(healthZone.getByTestId("system-card-hexomux")).toContainText("hexomuxd");
  await expect(healthZone.getByTestId("system-card-tmux")).toContainText("tmux (optional)");
  await beat(page, 700);

  // 2. Create Grid workspace via UI
  await page.getByRole("button", { name: "+ New workspace" }).click();
  await page.getByRole("textbox", { name: "Workspace name" }).fill(slug);
  await page.getByRole("button", { name: "Create" }).click();
  await expect(page).toHaveURL(new RegExp(`/workspace/${slug}/tab_`), { timeout: 15_000 });

  const hostRes = await request.get("/api/grid/host");
  const hostBody = (await hostRes.json()) as {
    workspaces: Array<{ id: string; slug: string }>;
  };
  const ws = hostBody.workspaces.find((w) => w.slug === slug);
  expect(ws).toBeTruthy();

  const wsRes = await request.get(`/api/grid/workspaces/${ws!.id}`);
  const wsBody = (await wsRes.json()) as {
    workspace: {
      rev: number;
      tab_order: string[];
      tabs: Record<string, { focused_stack_id: string; layout: { active_surface_id: string } }>;
    };
  };
  const tabId = wsBody.workspace.tab_order[0];
  const tab = wsBody.workspace.tabs[tabId];
  const sfcTerm = tab.layout.active_surface_id;
  const stack1Id = tab.focused_stack_id;

  const term1 = page.getByTestId(`grid-terminal-${sfcTerm}`);
  await expect(term1).toHaveAttribute("data-is-owner", "true", { timeout: 10_000 });
  await term1.click();
  await page.keyboard.type("echo 'Pure HexoMux Ready'");
  await page.keyboard.press("Enter");
  await expect(term1.getByTestId("grid-accessible-layer")).toContainText("Pure HexoMux Ready", {
    timeout: 10_000,
  });
  await beat(page, 700);

  // 3. Add split webview surface
  const webAdd = await request.post(`/api/grid/workspaces/${ws!.id}/surfaces/add`, {
    data: {
      expected_rev: wsBody.workspace.rev,
      tab_id: tabId,
      target_stack_id: stack1Id,
      split_dir: "h",
      split_after: true,
      surface: {
        kind: "webview",
        title: "Docs Stub",
        webview: { url: stub.url },
      },
    },
  });
  expect(webAdd.ok()).toBe(true);
  const webAddBody = (await webAdd.json()) as { surface: { id: string } };

  await page.goto(`/workspace/${slug}/${tabId}`);
  if (isMobileProject) {
    await expect(page.getByTestId("grid-mobile-stack-bar")).toBeVisible({ timeout: 10_000 });
    await page.getByTestId("grid-mobile-stack-pill-1").click();
    await expect(page.getByTestId(`grid-webview-surface-${webAddBody.surface.id}`)).toBeVisible({
      timeout: 10_000,
    });
    await beat(page, 700);
    await page.getByTestId("grid-mobile-stack-pill-0").click();
  } else {
    await expect(page.getByTestId(`grid-webview-surface-${webAddBody.surface.id}`)).toBeVisible({
      timeout: 10_000,
    });
    await beat(page, 800);
  }

  // 4. Plan DAG -> Chart in Tab -> pure HexoMux Grid tab
  await page.goto(`/plan/${PURE_PLAN_ID}`);
  if (isMobileProject) {
    const mobilePlan = page.getByTestId("mobile-plan-view");
    await expect(mobilePlan).toBeVisible({ timeout: 10_000 });
    await beat(page, 600);
    await mobilePlan.getByText("SHL-14").first().click();
    const drawer = page.getByTestId("mobile-issue-inspector");
    await expect(drawer).toBeVisible({ timeout: 10_000 });
    await beat(page, 500);
    await drawer.getByRole("button", { name: "◆ Chart in Tab" }).click();
  } else {
    await expect(page.getByTestId("plan-header")).toBeVisible({ timeout: 10_000 });
    await beat(page, 600);
    await page.getByTestId("dag-node-SHL-14").click();
    const inspector = page.getByTestId("issue-inspector");
    await expect(inspector).toBeVisible({ timeout: 10_000 });
    await beat(page, 500);
    await inspector.getByRole("button", { name: "◆ Chart in Tab" }).click();
  }

  await expect.poll(() => chartedKeys).toEqual(["SHL-14"]);
  await expect(page).toHaveURL(new RegExp(`/workspace/${slug}/tab_[^#]+#sfc_`), {
    timeout: 15_000,
  });
  await beat(page, 900);
});
