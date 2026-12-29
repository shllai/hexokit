/**
 * Demo: `/workspace` top-bar chrome parity, zero-shift inline tab rename,
 * solo-surface header promotion -> split delegation, expandable `StatusBar`,
 * on-demand diagnostics popover, and `⌘J` Quake Terminal drawer on desktop
 * (`1280×800`) and mobile (`375×812`) (`just demo grid-topbar-statusbar`).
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

test("grid /workspace top-bar chrome, solo header promotion, inline rename, and expandable StatusBar", async ({
  page,
  request,
}, testInfo) => {
  const isMobileProject = testInfo.project.name === "mobile";

  const hostRes = await request.get("/api/grid/host");
  const hostBody = (await hostRes.json()) as { host: { rev: number } };
  const wsRes = await request.post("/api/grid/workspaces", {
    data: {
      expected_rev: hostBody.host.rev,
      slug: "demo-ws",
      name: "Demo Workspace",
      default_cwd: "/tmp",
      ephemeral: true,
    },
  });
  expect(wsRes.ok()).toBe(true);
  const wsBody = (await wsRes.json()) as { workspace: { id: string; rev: number; slug: string } };

  const tabRes = await request.post(`/api/grid/workspaces/${wsBody.workspace.id}/tabs`, {
    data: {
      expected_rev: wsBody.workspace.rev,
      title: "Build",
      surface: { kind: "terminal", title: "Shell", terminal: { cwd: "/tmp" } },
    },
  });
  expect(tabRes.ok()).toBe(true);
  const tabBody = (await tabRes.json()) as {
    tab: { id: string; focused_stack_id: string; layout: { active_surface_id: string } };
  };

  await page.goto(`/workspace/${wsBody.workspace.slug}/${tabBody.tab.id}`);
  await expect(page.getByTestId("grid-workspace-content")).toBeVisible();
  await beat(page, 600);

  const heading = page.getByTestId("workspace-tab-heading");

  if (!isMobileProject) {
    // 1. Solo surface + zero-shift inline tab rename (when present on After build)
    const renameBtn = heading.getByRole("button", { name: "Rename tab Build" });
    if ((await renameBtn.count()) > 0) {
      await renameBtn.click();
      const input = page.getByRole("textbox", { name: "Tab name" });
      await input.fill("Deploy");
      await page.keyboard.press("Enter");
      await expect(heading.getByRole("button", { name: "Rename tab Deploy" })).toBeVisible();
      await beat(page, 500);

      // 2. Solo-to-split transition via promoted Row 2 Add Surface button
      await page.getByTestId("grid-solo-add-surface").click();
      await beat(page, 300);
      await page.getByTestId("grid-solo-add-webview").click();
      await expect(page.getByTestId(`grid-stack-header-${tabBody.tab.focused_stack_id}`)).toBeVisible();
      await beat(page, 700);

      // 3. Diagnostics popover + Expand StatusBar + Quake Terminal drawer
      await page.getByTestId("grid-diagnostics-trigger").click();
      await expect(page.getByTestId("grid-diagnostics-popover")).toBeVisible();
      await beat(page, 600);
      await page.keyboard.press("Escape");

      await page.getByRole("button", { name: "Expand status bar" }).click();
      await expect(page.getByTestId("status-bar")).toBeVisible();
      await beat(page, 600);

      await page.getByTestId("quake-launcher").click();
      await expect(page.getByTestId("quake-terminal")).toBeVisible();
      await beat(page, 700);
      await page.keyboard.press("Escape");
      await beat(page, 400);
    } else {
      // Before build fallback: showcase old top bar, unconditional stack header, and debug footer
      await page.getByTestId(`grid-stack-add-${tabBody.tab.focused_stack_id}`).click();
      await beat(page, 500);
      await page.getByTestId(`grid-add-surface-webview-${tabBody.tab.focused_stack_id}`).click();
      await beat(page, 800);
    }
  } else {
    // Mobile: showcase solo mobile top bar + inline tab rename + drawer
    const renameBtn = heading.getByRole("button", { name: "Rename tab Build" });
    if ((await renameBtn.count()) > 0) {
      await renameBtn.click();
      const input = page.getByRole("textbox", { name: "Tab name" });
      await input.fill("Deploy");
      await page.keyboard.press("Enter");
      await expect(heading.getByRole("button", { name: "Rename tab Deploy" })).toBeVisible();
      await beat(page, 500);
    }
    const navToggle = page.getByRole("button", { name: "Toggle navigation" }).first();
    await navToggle.click();
    await expect(page.getByTestId("grid-sidebar")).toBeVisible();
    await beat(page, 600);
    await navToggle.click();
    await beat(page, 400);
  }
});
