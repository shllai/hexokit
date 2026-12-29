/**
 * Desktop Electron shell pure-HexoMux end-to-end qualification: launches the
 * compiled Electron shell against the isolated e2e rig with a temporary
 * `userData` directory seeded to `e2e-a` (`127.0.0.1`), verifies Host Health
 * (`hexomuxd` primary, `tmux` optional), creates a Grid workspace via UI, runs
 * a live `<GridTerminal>` round-trip over `hexomuxd`, mounts a mixed-surface
 * split with a native `WebContentsView` webview guest (`runkitShell.web`),
 * opens Plan DAG (`/plan/$id` with mocked `/api/plans*` and live `/api/grid/*`),
 * and triggers `Chart in Tab` to land on the spawned Grid workspace tab.
 *
 * Shared setup:
 * - `beforeAll` / `afterAll` manage a spec-owned loopback HTTP stub for the
 *   native `WebContentsView` guest (guest requests originate in Electron's
 *   `persist:rk-web:<hostId>` session partition, so a real listener is used).
 * - `beforeEach` / `afterEach` create and clean up a fresh `mkdtemp` userData
 *   profile (`seedHosts`) plus wipe all Grid workspaces on the rig via
 *   `/api/grid/*` so no orphaned `hexomuxd` processes remain.
 */
import { expect, test, type ElectronApplication, type Page } from "@playwright/test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  PURE_PLAN_ID,
  cleanGridWorkspaces,
  mockPureHexomuxPlans,
  startWebviewStub,
} from "../../../frontend/tests/e2e/_pure-hexomux-plan-mock";
import { hostOrigins, launchShell, pageByOrigin, seedHosts, viewTree } from "./_shell";

const READY_TIMEOUT = process.env.CI ? 20_000 : 10_000;
const { a } = hostOrigins();

let stub: Awaited<ReturnType<typeof startWebviewStub>>;
let profile: string;
let app: ElectronApplication;
let hostPage: Page;

test.beforeAll(async () => {
  stub = await startWebviewStub();
});

test.afterAll(async () => {
  await stub.close();
});

test.beforeEach(async () => {
  profile = mkdtempSync(join(tmpdir(), "rk-desktop-pure-grid-"));
  seedHosts(profile);
  app = await launchShell(profile);
  hostPage = await pageByOrigin(app, a, READY_TIMEOUT);
  await cleanGridWorkspaces(hostPage.request, a);
});

test.afterEach(async () => {
  try {
    if (hostPage) {
      await cleanGridWorkspaces(hostPage.request, a).catch(() => {});
    }
    await app?.close().catch(() => {});
  } finally {
    if (profile) rmSync(profile, { recursive: true, force: true });
  }
});

test.describe("Desktop Shell Pure-HexoMux qualification", () => {
  /**
   * Proves: the compiled Electron shell supports the complete pure-HexoMux
   * flow — `/` Host Health (`hexomuxd` primary, `tmux` optional), Grid
   * workspace creation, live `<GridTerminal>` over `hexomuxd`, mixed-surface
   * split with a native `WebContentsView` guest (`runkitShell.web`), Plan DAG
   * inspection, and `Chart in Tab` focusing the new Grid workspace tab.
   *
   * Steps:
   * 1. Verify `/` inside the Electron shell shows `hexomuxd` primary and
   *    `tmux (optional)` in `Host Health`.
   * 2. Click `+ New workspace`, create `pure-grid-shell`, and verify a live
   *    `<GridTerminal>` echo round-trip over `hexomuxd`.
   * 3. Split-add a `webview` surface pointing at the loopback stub, reload the
   *    tab, and assert both `web-native-placeholder` and a visible native
   *    `WebContentsView` loaded at the stub URL in `viewTree(app)`.
   * 4. Navigate to `/plan/<id>`, click `SHL-14`, click `◆ Chart in Tab`, and
   *    assert the Electron shell navigates to
   *    `/workspace/pure-grid-shell/<tab>#<surface>` with the live terminal.
   */
  test("Host Health -> Grid workspace -> live GridTerminal + native WebContentsView -> Plan DAG -> Chart in Tab", async () => {
    test.setTimeout(60_000);
    const { chartedKeys } = await mockPureHexomuxPlans(hostPage, "pure-grid-shell", a);

    // 1. Host Health
    await hostPage.goto(`${a}/`);
    const healthZone = hostPage.getByRole("region", { name: "Host health" });
    await expect(healthZone).toBeVisible({ timeout: READY_TIMEOUT });
    await expect(healthZone.getByTestId("system-card-hexomux")).toContainText("hexomuxd");
    await expect(healthZone.getByTestId("system-card-tmux")).toContainText("tmux (optional)");

    // 2. Create Grid workspace via UI
    await hostPage.getByRole("button", { name: "+ New workspace" }).click();
    const nameInput = hostPage.getByRole("textbox", { name: "Workspace name" });
    await expect(nameInput).toBeVisible({ timeout: READY_TIMEOUT });
    await nameInput.fill("pure-grid-shell");
    await hostPage.getByRole("button", { name: "Create" }).click();

    await expect(hostPage).toHaveURL(/\/workspace\/pure-grid-shell\/tab_/, {
      timeout: READY_TIMEOUT,
    });

    const hostRes = await hostPage.request.get(`${a}/api/grid/host`);
    const hostBody = (await hostRes.json()) as {
      workspaces: Array<{ id: string; slug: string }>;
    };
    const ws = hostBody.workspaces.find((w) => w.slug === "pure-grid-shell");
    expect(ws).toBeTruthy();

    const wsRes = await hostPage.request.get(`${a}/api/grid/workspaces/${ws!.id}`);
    const wsBody = (await wsRes.json()) as {
      workspace: {
        rev: number;
        tab_order: string[];
        tabs: Record<
          string,
          { focused_stack_id: string; layout: { active_surface_id: string } }
        >;
      };
    };
    const initialTabId = wsBody.workspace.tab_order[0];
    const initialTab = wsBody.workspace.tabs[initialTabId];
    const initialSurfaceId = initialTab.layout.active_surface_id;
    const stack1Id = initialTab.focused_stack_id;

    const term1 = hostPage.getByTestId(`grid-terminal-${initialSurfaceId}`);
    await expect(term1).toBeVisible({ timeout: READY_TIMEOUT });
    await expect(term1).toHaveAttribute("data-is-owner", "true", { timeout: READY_TIMEOUT });
    await term1.click();
    await hostPage.keyboard.type("echo SHELL_PURE_HEXOMUX_OK");
    await hostPage.keyboard.press("Enter");
    await expect(term1.getByTestId("grid-accessible-layer")).toContainText(
      "SHELL_PURE_HEXOMUX_OK",
      { timeout: READY_TIMEOUT },
    );

    // 3. Add split webview surface and verify native WebContentsView guest
    const webAdd = await hostPage.request.post(`${a}/api/grid/workspaces/${ws!.id}/surfaces/add`, {
      data: {
        expected_rev: wsBody.workspace.rev,
        tab_id: initialTabId,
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
    const webAddBody = (await webAdd.json()) as { surface: { id: string } };

    await hostPage.goto(`${a}/workspace/pure-grid-shell/${initialTabId}`);
    await expect(hostPage.getByTestId(`grid-webview-surface-${webAddBody.surface.id}`)).toBeVisible({
      timeout: READY_TIMEOUT,
    });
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

    // 4. Plan DAG -> Chart in Tab -> pure HexoMux Grid tab focus
    await hostPage.goto(`${a}/plan/${PURE_PLAN_ID}`);
    await expect(hostPage.getByTestId("plan-header")).toBeVisible({ timeout: READY_TIMEOUT });
    await hostPage.getByTestId("dag-node-SHL-14").click();
    const inspector = hostPage.getByTestId("issue-inspector");
    await expect(inspector).toBeVisible({ timeout: READY_TIMEOUT });
    await inspector.getByRole("button", { name: "◆ Chart in Tab" }).click();

    await expect.poll(() => chartedKeys).toEqual(["SHL-14"]);
    await expect(hostPage).toHaveURL(/\/workspace\/pure-grid-shell\/tab_[^#]+#sfc_/, {
      timeout: READY_TIMEOUT,
    });

    const hashSurfaceId = new URL(hostPage.url()).hash.slice(1);
    const chartedTerm = hostPage.getByTestId(`grid-terminal-${hashSurfaceId}`);
    await expect(chartedTerm).toBeVisible({ timeout: READY_TIMEOUT });
    await expect(chartedTerm).toHaveAttribute("data-is-owner", "true", { timeout: READY_TIMEOUT });
  });
});
