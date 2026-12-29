/**
 * Demo: Pure Grid-native `/` Host Overview, workspace creation, `/workspace/$slug`
 * navigation, shared `<GridSidebar>` / `<GridStatusBar>` chrome, and legacy
 * `/$server/$window` -> `NotFoundPage` fallback on desktop (`1280×800`) and
 * mobile (`375×812`) (`just demo grid-host-overview`).
 *
 * Shared setup:
 * - `beforeEach` and `afterEach` clear all Grid workspaces on the isolated rig
 *   so recordings start cleanly and leave no stray `hexomuxd` daemons.
 */
import type { APIRequestContext } from "@playwright/test";
import { beat, expect, test } from "./_demo";

async function cleanGrid(request: APIRequestContext): Promise<void> {
  const hostRes = await request.get("/api/grid/host");
  if (!hostRes.ok()) return;
  const hostBody = (await hostRes.json()) as {
    host?: { rev: number; workspace_order?: string[] };
  };
  let rev = hostBody.host?.rev ?? 0;
  for (const wsId of hostBody.host?.workspace_order ?? []) {
    const del = await request.post(`/api/grid/workspaces/${wsId}/delete`, {
      data: { expected_rev: rev, force: true },
    });
    if (del.ok()) {
      const b = (await del.json()) as { host?: { rev: number } };
      rev = b.host?.rev ?? rev + 1;
    }
  }
}

test.beforeEach(async ({ request }) => {
  await cleanGrid(request);
});

test.afterEach(async ({ request }) => {
  await cleanGrid(request);
});

test("pure Grid / Host Overview, workspace creation, /workspace/$slug navigation, and legacy route NotFoundPage", async ({
  page,
  request,
}) => {
  const hostRes = await request.get("/api/grid/host");
  const hostBody = (await hostRes.json()) as { host: { rev: number } };
  const wsRes = await request.post("/api/grid/workspaces", {
    data: {
      expected_rev: hostBody.host.rev,
      slug: "alpha",
      name: "Alpha Workspace",
      default_cwd: "/tmp",
    },
  });
  expect(wsRes.ok()).toBe(true);

  // 1. Open pure Grid `/` Host Overview
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Host Overview" })).toBeVisible();
  await expect(page.getByTestId("grid-workspace-card-alpha")).toBeVisible();
  await beat(page, 900);

  // 2. Create a new Grid workspace from `/` -> navigates to /workspace/beta-workspace/tab_...
  await page.getByRole("button", { name: "+ New workspace" }).click();
  await page.getByRole("textbox", { name: "Workspace name" }).fill("Beta Workspace");
  await page.getByRole("button", { name: "Create", exact: true }).click();
  await expect(page).toHaveURL(/\/workspace\/beta_workspace\/tab_[A-Za-z0-9]+$/);
  await expect(page.getByTestId("grid-workspace-content")).toBeVisible();
  await beat(page, 900);

  // 3. Navigate to Alpha Workspace via /workspace/alpha
  await page.goto("/workspace/alpha");
  await expect(page.getByTestId("grid-workspace-content")).toBeVisible();
  await beat(page, 800);

  // 4. Legacy tmux route falls through cleanly to NotFoundPage below persistent TopBar
  await page.goto("/legacy-server/0");
  await expect(page.getByRole("heading", { name: "Page not found" })).toBeVisible();
  await beat(page, 800);
});
