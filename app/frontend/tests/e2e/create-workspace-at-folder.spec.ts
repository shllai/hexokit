import { test, expect, type APIRequestContext } from "@playwright/test";
import { mkdirSync, rmSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { READY_TIMEOUT } from "./_ready";

/**
 * Pure Grid behavioral contract for creating a workspace at a folder from `/`:
 * the "New workspace" dialog's optional folder field persists `default_cwd` on
 * the created Grid workspace in `state.db`, spawns its initial terminal tab,
 * and navigates directly to `/workspace/$slug/$tab`.
 *
 * Shared setup: creates a temporary folder under `$HOME/.cache` in `beforeAll`
 * and cleans up both that folder and all created Grid workspaces in `afterAll`.
 */

const FOLDER_BASENAME = `qm52-grid-${process.pid}`;
const FOLDER_GROUP = `qm52_grid_${process.pid}`;
const FOLDER_ABS = join(homedir(), ".cache", "rk-e2e-qm52", FOLDER_BASENAME);
const FOLDER_TILDE = `~/.cache/rk-e2e-qm52/${FOLDER_BASENAME}`;
const WS_AT_FOLDER = `qmf_${process.pid}_${Date.now().toString().slice(-4)}`;
const WS_BLANK = `qmb_${process.pid}_${Date.now().toString().slice(-4)}`;

async function cleanGridWorkspaces(request: APIRequestContext): Promise<void> {
  const hostRes = await request.get("/api/grid/host");
  if (!hostRes.ok()) return;
  const hostBody = (await hostRes.json()) as {
    host?: { rev: number; workspace_order?: string[] };
  };
  let rev = hostBody.host?.rev ?? 0;
  for (const wsId of hostBody.host?.workspace_order ?? []) {
    const delRes = await request.post(`/api/grid/workspaces/${wsId}/delete`, {
      data: { expected_rev: rev, force: true },
    });
    if (delRes.ok()) {
      const delBody = (await delRes.json()) as { host?: { rev: number } };
      rev = delBody.host?.rev ?? rev + 1;
    }
  }
}

test.describe("Create Grid workspace at a folder", () => {
  test.beforeAll(() => {
    mkdirSync(FOLDER_ABS, { recursive: true });
  });

  test.beforeEach(async ({ request }) => {
    await cleanGridWorkspaces(request);
  });

  test.afterAll(async ({ request }) => {
    await cleanGridWorkspaces(request);
    rmSync(join(homedir(), ".cache", "rk-e2e-qm52"), { recursive: true, force: true });
  });

  /**
   * Proves: entering a folder in `+ New workspace` derives the workspace name
   * from the folder, persists `default_cwd`, creates an initial terminal tab,
   * and navigates directly to `/workspace/<slug>/<tab>`.
   *
   * Steps:
   * 1. Open `/` and click `+ New workspace`.
   * 2. Fill `Workspace folder` with `FOLDER_TILDE`; verify `Workspace name`
   *    auto-fills to `FOLDER_GROUP`, then overwrite with `WS_AT_FOLDER`.
   * 3. Click `Create`; assert URL matches `/workspace/${WS_AT_FOLDER}/tab_...`.
   * 4. Query `GET /api/grid/host` and assert the workspace carries
   *    `default_cwd === FOLDER_TILDE` and `tab_count === 1`.
   */
  test("creates a Grid workspace rooted at the chosen folder", async ({ page, request }) => {
    test.setTimeout(45_000);
    await page.setViewportSize({ width: 1024, height: 768 });
    await page.goto("/");

    await page.getByRole("button", { name: "+ New workspace" }).click();
    const nameInput = page.getByRole("textbox", { name: "Workspace name" });
    const folderInput = page.getByRole("combobox", { name: "Workspace folder" });
    await expect(nameInput).toBeVisible({ timeout: READY_TIMEOUT });

    await folderInput.fill(FOLDER_TILDE);
    await expect(nameInput).toHaveValue(FOLDER_GROUP);
    await nameInput.fill(WS_AT_FOLDER);
    await page.getByRole("button", { name: "Create", exact: true }).click();

    await expect(page).toHaveURL(new RegExp(`/workspace/${WS_AT_FOLDER}/tab_[A-Za-z0-9]+$`), {
      timeout: READY_TIMEOUT,
    });

    const hostRes = await request.get("/api/grid/host");
    const hostBody = (await hostRes.json()) as {
      workspaces: Array<{ slug: string; default_cwd?: string; tab_count: number }>;
    };
    const ws = hostBody.workspaces.find((w) => w.slug === WS_AT_FOLDER);
    expect(ws).toBeTruthy();
    expect(ws?.default_cwd).toBe(FOLDER_TILDE);
    expect(ws?.tab_count).toBe(1);
  });

  /**
   * Proves: creating a Grid workspace without a folder lands directly in its
   * initial tab on `/workspace/<slug>/<tab>` and the dialog blocks creating a
   * duplicate workspace name.
   *
   * Steps:
   * 1. Open `/`, click `+ New workspace`, fill only `WS_BLANK`, click `Create`.
   * 2. Assert URL lands on `/workspace/${WS_BLANK}/tab_...`.
   * 3. Return to `/`, reopen `+ New workspace`, type `WS_BLANK`, and assert
   *    the already-exists hint shows and `Create` is disabled.
   */
  test("blank folder creates workspace and duplicate name is blocked", async ({ page }) => {
    test.setTimeout(45_000);
    await page.setViewportSize({ width: 1024, height: 768 });
    await page.goto("/");

    await page.getByRole("button", { name: "+ New workspace" }).click();
    const nameInput = page.getByRole("textbox", { name: "Workspace name" });
    await expect(nameInput).toBeVisible({ timeout: READY_TIMEOUT });
    await nameInput.fill(WS_BLANK);
    await page.getByRole("button", { name: "Create", exact: true }).click();

    await expect(page).toHaveURL(new RegExp(`/workspace/${WS_BLANK}/tab_[A-Za-z0-9]+$`), {
      timeout: READY_TIMEOUT,
    });

    await page.goto("/");
    await page.getByRole("button", { name: "+ New workspace" }).click();
    await page.getByRole("textbox", { name: "Workspace name" }).fill(WS_BLANK);
    await expect(page.getByText(`A workspace named ${WS_BLANK} already exists`)).toBeVisible({
      timeout: READY_TIMEOUT,
    });
    await expect(page.getByRole("button", { name: "Create", exact: true })).toBeDisabled();
  });
});
