import { expect, test } from "@playwright/test";
import {
  PURE_PLAN_ID,
  cleanGridWorkspaces,
  mockPureHexomuxPlans,
  startWebviewStub,
} from "./_pure-hexomux-plan-mock";

/**
 * Pure-HexoMux end-to-end qualification: fresh start on `/` (Host Health
 * highlighting `hexomuxd` as primary and `tmux` as optional) → create Grid
 * workspace via UI → live `<GridTerminal>` over `hexomuxd` → mixed surfaces
 * (Terminal + Webview loopback stub + secondary Terminal) → Plan DAG
 * (`/plan/$id`) → `Chart in Tab` → pure HexoMux Grid workspace tab focus.
 *
 * Shared setup:
 * - `beforeAll` / `afterAll` manage a spec-owned loopback HTTP stub for the
 *   `GridWebviewSurface` iframe so no external network calls occur.
 * - `beforeEach` / `afterEach` wipe all Grid workspaces via `/api/grid/*` so
 *   every run starts clean and leaves zero orphaned `hexomuxd` processes.
 * - Only `/api/plans*` is mocked (`mockPureHexomuxPlans`); `/api/health`,
 *   `/api/grid/*`, `hexomuxd`, and `/ws/grid/terminals` are 100% live.
 */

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

test.describe("Pure-HexoMux Grid qualification", () => {
  /**
   * Proves: a fresh pure-HexoMux user journey works end-to-end from `/` Host
   * Health (`hexomuxd` primary, `tmux` optional) through UI workspace creation,
   * live `hexomuxd` terminal round-trip, mixed surfaces (Terminal + Webview +
   * secondary Terminal), Plan DAG inspection, and `Chart in Tab` landing on
   * `/workspace/$workspace/$tab#<surface>`.
   *
   * Steps:
   * 1. Visit `/` and verify `Host Health` renders `hexomuxd` as primary and
   *    `tmux (optional)` as optional, with no legacy `/$server` links.
   * 2. Click `+ New workspace`, fill `pure-grid`, and submit to land on
   *    `/workspace/pure-grid/<tab>` with a live `<GridTerminal>` over `hexomuxd`.
   * 3. Type an echo marker in `<GridTerminal>` and verify live shell output.
   * 4. Add a split `webview` surface pointing at the loopback stub plus a
   *    secondary `terminal` surface in a stack, verifying the stub iframe loads.
   * 5. Navigate to `/plan/<id>`, inspect `SHL-14`, click `◆ Chart in Tab`,
   *    and verify navigation lands on `/workspace/pure-grid/<newTab>#<newSfc>`
   *    with the newly spawned live `<GridTerminal>` owning its `hexomuxd` pane.
   */
  test("fresh start -> Host Health -> create Grid workspace -> mixed surfaces -> Plan DAG -> Chart in Tab", async ({
    page,
    request,
  }) => {
    test.setTimeout(45_000);
    const { chartedKeys } = await mockPureHexomuxPlans(page, "pure-grid");

    // 1. Fresh start at / -> Host Health hierarchy + zero legacy /$server links
    await page.goto("/");
    const healthZone = page.getByRole("region", { name: "Host health" });
    await expect(healthZone).toBeVisible({ timeout: 10_000 });
    await expect(healthZone.getByTestId("system-card-hexomux")).toContainText("hexomuxd");
    await expect(healthZone.getByTestId("system-card-tmux")).toContainText("tmux (optional)");
    const hrefs = await page.locator("a[href]").evaluateAll((els) =>
      els.map((el) => el.getAttribute("href") ?? ""),
    );
    for (const href of hrefs) {
      expect(href).toMatch(/^(\/|\/workspace(\/.*)?|\/plan\/.*)$/);
    }

    // 2. Create Grid workspace via UI (+ New workspace -> CreateWorkspaceDialog)
    await page.getByRole("button", { name: "+ New workspace" }).click();
    const nameInput = page.getByRole("textbox", { name: "Workspace name" });
    await expect(nameInput).toBeVisible();
    await nameInput.fill("pure-grid");
    await page.getByRole("button", { name: "Create" }).click();

    await expect(page).toHaveURL(/\/workspace\/pure-grid\/tab_/, { timeout: 15_000 });

    // Resolve created workspace/tab/surface IDs from live store
    const hostRes = await request.get("/api/grid/host");
    const hostBody = (await hostRes.json()) as {
      workspaces: Array<{ id: string; slug: string }>;
    };
    const ws = hostBody.workspaces.find((w) => w.slug === "pure-grid");
    expect(ws).toBeTruthy();

    const wsRes = await request.get(`/api/grid/workspaces/${ws!.id}`);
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

    // 3. Verify live GridTerminal over hexomuxd
    const term1 = page.getByTestId(`grid-terminal-${initialSurfaceId}`);
    await expect(term1).toBeVisible({ timeout: 10_000 });
    await expect(term1).toHaveAttribute("data-is-owner", "true", { timeout: 10_000 });
    await term1.click();
    await page.keyboard.type("echo PURE_HEXOMUX_TERM1_OK");
    await page.keyboard.press("Enter");
    await expect(term1.getByTestId("grid-accessible-layer")).toContainText("PURE_HEXOMUX_TERM1_OK", {
      timeout: 10_000,
    });

    // 4. Add mixed surfaces: Webview (horizontal split) + secondary Terminal in Stack 2
    const webAdd = await request.post(`/api/grid/workspaces/${ws!.id}/surfaces/add`, {
      data: {
        expected_rev: wsBody.workspace.rev,
        tab_id: initialTabId,
        target_stack_id: stack1Id,
        split_dir: "h",
        split_after: true,
        surface: {
          kind: "webview",
          title: "Stub Webview",
          webview: { url: stub.url },
        },
      },
    });
    expect(webAdd.ok()).toBe(true);
    const webAddBody = (await webAdd.json()) as {
      workspace: {
        rev: number;
        tabs: Record<string, { layout: { children: Array<{ id: string }> } }>;
      };
      surface: { id: string };
    };
    const stack2Id = webAddBody.workspace.tabs[initialTabId].layout.children[1].id;

    const term2Add = await request.post(`/api/grid/workspaces/${ws!.id}/surfaces/add`, {
      data: {
        expected_rev: webAddBody.workspace.rev,
        tab_id: initialTabId,
        target_stack_id: stack2Id,
        surface: {
          kind: "terminal",
          title: "Second Shell",
          terminal: { cwd: "/tmp" },
        },
      },
    });
    expect(term2Add.ok()).toBe(true);
    const term2Body = (await term2Add.json()) as { surface: { id: string } };

    // Reload tab to pick up API-added split surfaces and verify webview + secondary terminal
    await page.goto(`/workspace/pure-grid/${initialTabId}`);
    const webChip = page.getByTestId(`grid-surface-chip-${webAddBody.surface.id}`);
    await expect(webChip).toBeVisible({ timeout: 10_000 });
    await webChip.click();
    await expect(page.getByTestId(`grid-webview-surface-${webAddBody.surface.id}`)).toBeVisible({
      timeout: 10_000,
    });
    const webIframe = page.locator("iframe").first();
    await expect(webIframe).toBeVisible({ timeout: 10_000 });
    await expect(
      page.frameLocator("iframe").first().getByTestId("pure-hexomux-webview-stub"),
    ).toContainText("PURE HEXOMUX WEBVIEW", { timeout: 10_000 });

    const term2Chip = page.getByTestId(`grid-surface-chip-${term2Body.surface.id}`);
    await term2Chip.click();
    await expect(page.getByTestId(`grid-terminal-${term2Body.surface.id}`)).toBeVisible({
      timeout: 10_000,
    });

    // 5. Open Plan DAG (/plan/$id) -> inspect SHL-14 -> Chart in Tab -> pure HexoMux Grid tab
    await page.goto(`/plan/${PURE_PLAN_ID}`);
    await expect(page.getByTestId("plan-header")).toBeVisible({ timeout: 10_000 });
    await page.getByTestId("dag-node-SHL-14").click();
    const inspector = page.getByTestId("issue-inspector");
    await expect(inspector).toBeVisible();
    await inspector.getByRole("button", { name: "◆ Chart in Tab" }).click();

    await expect.poll(() => chartedKeys).toEqual(["SHL-14"]);
    await expect(page).toHaveURL(/\/workspace\/pure-grid\/tab_[^#]+#sfc_/, {
      timeout: 15_000,
    });

    const hashSurfaceId = new URL(page.url()).hash.slice(1);
    const chartedTerm = page.getByTestId(`grid-terminal-${hashSurfaceId}`);
    await expect(chartedTerm).toBeVisible({ timeout: 10_000 });
    await expect(chartedTerm).toHaveAttribute("data-is-owner", "true", { timeout: 10_000 });
  });
});
