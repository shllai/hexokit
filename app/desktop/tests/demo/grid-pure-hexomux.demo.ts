/**
 * Demo: Electron desktop shell pure-HexoMux flow (`just demo grid-pure-hexomux`) —
 * `/` Host Health (`hexomuxd` primary, `tmux` optional) -> create Grid
 * workspace -> live `<GridTerminal>` over `hexomuxd` -> mixed-surface split
 * with a native `WebContentsView` webview guest -> Plan DAG -> `Chart in Tab`
 * -> pure HexoMux Grid workspace tab.
 *
 * Shared setup:
 * - `beforeAll` / `afterAll` manage a spec-owned loopback HTTP stub for the
 *   native `WebContentsView` guest.
 * - `beforeEach` / `afterEach` wipe all Grid workspaces via `/api/grid/*` so
 *   recordings start cleanly and leave zero orphaned `hexomuxd` daemons.
 */
import {
  PURE_PLAN_ID,
  cleanGridWorkspaces,
  mockPureHexomuxPlans,
  startWebviewStub,
} from "../../../frontend/tests/e2e/_pure-hexomux-plan-mock";
import { hostOrigins, viewTree } from "../e2e/_shell";
import { READY_TIMEOUT, beat, expect, pace, test } from "./_demo";

let stub: Awaited<ReturnType<typeof startWebviewStub>>;
const { a } = hostOrigins();

test.beforeAll(async () => {
  stub = await startWebviewStub();
});

test.afterAll(async () => {
  await stub.close();
});

test.beforeEach(async ({ hostPage }) => {
  await cleanGridWorkspaces(hostPage.request, a);
});

test.afterEach(async ({ hostPage }) => {
  await cleanGridWorkspaces(hostPage.request, a).catch(() => {});
});

test("electron shell pure HexoMux flow with native WebContentsView and Plan Chart in Tab", async ({
  app,
  hostPage,
}) => {
  const slug = "pure-shell";
  const { chartedKeys } = await mockPureHexomuxPlans(hostPage, slug, a);

  // 1. Host Health
  await hostPage.goto(`${a}/`);
  const healthZone = hostPage.getByRole("region", { name: "Host health" });
  await expect(healthZone).toBeVisible({ timeout: READY_TIMEOUT });
  await expect(healthZone.getByTestId("system-card-hexomux")).toContainText("hexomuxd");
  await expect(healthZone.getByTestId("system-card-tmux")).toContainText("tmux (optional)");
  await beat(hostPage, 800);

  // 2. Create Grid workspace via UI
  await hostPage.getByRole("button", { name: "+ New workspace" }).click();
  await pace(hostPage);
  await hostPage.getByRole("textbox", { name: "Workspace name" }).fill(slug);
  await pace(hostPage);
  await hostPage.getByRole("button", { name: "Create" }).click();
  await expect(hostPage).toHaveURL(new RegExp(`/workspace/${slug}/tab_`), {
    timeout: READY_TIMEOUT,
  });

  const hostRes = await hostPage.request.get(`${a}/api/grid/host`);
  const hostBody = (await hostRes.json()) as {
    workspaces: Array<{ id: string; slug: string }>;
  };
  const ws = hostBody.workspaces.find((w) => w.slug === slug);
  expect(ws).toBeTruthy();

  const wsRes = await hostPage.request.get(`${a}/api/grid/workspaces/${ws!.id}`);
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

  const term1 = hostPage.getByTestId(`grid-terminal-${sfcTerm}`);
  await expect(term1).toHaveAttribute("data-is-owner", "true", { timeout: READY_TIMEOUT });
  await term1.click();
  await hostPage.keyboard.type("echo 'Electron Pure HexoMux Ready'");
  await hostPage.keyboard.press("Enter");
  await expect(term1.getByTestId("grid-accessible-layer")).toContainText(
    "Electron Pure HexoMux Ready",
    { timeout: READY_TIMEOUT },
  );
  await beat(hostPage, 700);

  // 3. Add native WebContentsView split surface
  const webAdd = await hostPage.request.post(`${a}/api/grid/workspaces/${ws!.id}/surfaces/add`, {
    data: {
      expected_rev: wsBody.workspace.rev,
      tab_id: tabId,
      target_stack_id: stack1Id,
      split_dir: "h",
      split_after: true,
      surface: {
        kind: "webview",
        title: "Native Stub",
        webview: { url: stub.url },
      },
    },
  });
  expect(webAdd.ok()).toBe(true);
  await hostPage.goto(`${a}/workspace/${slug}/${tabId}`);
  await expect(hostPage.getByTestId("web-native-placeholder")).toBeVisible({
    timeout: READY_TIMEOUT,
  });
  await expect
    .poll(
      async () => {
        const tree = await viewTree(app);
        return tree.some((node) => node.visible && node.url.startsWith(stub.url));
      },
      { timeout: READY_TIMEOUT },
    )
    .toBe(true);
  await beat(hostPage, 900);

  // 4. Plan DAG -> Chart in Tab -> Grid workspace tab
  await hostPage.goto(`${a}/plan/${PURE_PLAN_ID}`);
  await expect(hostPage.getByTestId("plan-header")).toBeVisible({ timeout: READY_TIMEOUT });
  await beat(hostPage, 600);
  await hostPage.getByTestId("dag-node-SHL-14").click();
  await pace(hostPage);
  const inspector = hostPage.getByTestId("issue-inspector");
  await expect(inspector).toBeVisible({ timeout: READY_TIMEOUT });
  await beat(hostPage, 500);
  await inspector.getByRole("button", { name: "◆ Chart in Tab" }).click();

  await expect.poll(() => chartedKeys).toEqual(["SHL-14"]);
  await expect(hostPage).toHaveURL(new RegExp(`/workspace/${slug}/tab_[^#]+#sfc_`), {
    timeout: READY_TIMEOUT,
  });
  await beat(hostPage, 1000);
});
