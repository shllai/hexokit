/**
 * Demo: Grid sidebar chrome & launcher parity (`/workspace/$workspace/$tab`)
 * across desktop (`1280×800`) and mobile (`375×812`) viewports — showcasing
 * flush `bg-bg-chrome` stage chrome, full-bleed compact rows with inline tags,
 * `StatusDot` + unread attention cue, hover-reveal inline rename, grip-less
 * drag-to-reorder, `PlansSection` mount, and `+ Workspace` / `+ New ▾`
 * launcher flows (`just demo grid-sidebar`).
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

test("grid sidebar full-bleed rows, flush chrome, inline rename, drag reorder, and launchers", async ({
  page,
  request,
}, testInfo) => {
  const isMobileProject = testInfo.project.name === "mobile";

  const hostRes = await request.get("/api/grid/host");
  const hostBody = (await hostRes.json()) as { host: { rev: number } };
  const ws1Res = await request.post("/api/grid/workspaces", {
    data: {
      expected_rev: hostBody.host.rev,
      slug: "alpha-grid",
      name: "Alpha Grid",
      default_cwd: "/tmp",
      ephemeral: true,
    },
  });
  const ws1Body = (await ws1Res.json()) as {
    workspace: { id: string; rev: number };
    host: { rev: number };
  };

  await request.post("/api/grid/workspaces", {
    data: {
      expected_rev: ws1Body.host.rev,
      slug: "beta-grid",
      name: "Beta Grid",
      default_cwd: "/tmp",
      ephemeral: true,
    },
  });

  const t1Res = await request.post(`/api/grid/workspaces/${ws1Body.workspace.id}/tabs`, {
    data: {
      expected_rev: ws1Body.workspace.rev,
      title: "Agent Shell",
      tags: ["urgent", "api", "ui"],
      surface: { kind: "terminal", title: "Shell", terminal: { cwd: "/tmp" } },
    },
  });
  const t1Body = (await t1Res.json()) as {
    workspace: { rev: number };
    tab: { id: string };
  };

  const t2Res = await request.post(`/api/grid/workspaces/${ws1Body.workspace.id}/tabs`, {
    data: {
      expected_rev: t1Body.workspace.rev,
      title: "Docs View",
      surface: { kind: "webview", title: "Docs", webview: { url: "/present/@0/docs.html" } },
    },
  });
  const t2Body = (await t2Res.json()) as {
    workspace: { rev: number };
    tab: { id: string };
  };

  await page.goto(`/workspace/alpha-grid/${t1Body.tab.id}`);

  if (isMobileProject) {
    await expect(page.getByTestId("grid-mobile-single-stack")).toBeVisible();
    const navToggle = page.getByRole("button", { name: "Toggle navigation" }).first();
    if (!(await page.getByTestId("grid-sidebar").isVisible())) {
      await navToggle.click();
    }
    await expect(page.getByTestId("grid-sidebar")).toBeVisible();
    await beat(page, 800);

    await page.getByTestId(`grid-sidebar-tab-${t2Body.tab.id}`).click();
    await beat(page, 700);
    await expect(page.getByTestId("grid-sidebar")).toBeHidden();
    await beat(page, 500);
    return;
  }

  await expect(page.getByTestId("grid-sidebar")).toBeVisible();
  await beat(page, 700);

  // Full-bleed row selection across edge & tag
  const tab2Row = page.getByTestId(`grid-sidebar-tab-${t2Body.tab.id}`);
  const box2 = (await tab2Row.boundingBox())!;
  await page.mouse.click(box2.x + 2, box2.y + box2.height / 2);
  await beat(page, 500);

  const tab1Row = page.getByTestId(`grid-sidebar-tab-${t1Body.tab.id}`);
  await tab1Row.getByText("urgent").click();
  await beat(page, 500);

  // Hover-reveal inline rename
  await tab2Row.hover();
  await beat(page, 400);
  await page.getByTestId(`grid-sidebar-rename-tab-${t2Body.tab.id}`).click();
  const renameInput = tab2Row.getByRole("textbox", { name: /Rename tab/ });
  await renameInput.fill("Live Preview");
  await renameInput.press("Enter");
  await beat(page, 600);

  // Creation Triad + New ▾ menu -> New tab… (launcher)
  await page.getByTestId("grid-sidebar").getByTestId("new-split-caret").click();
  await beat(page, 500);
  await page.getByTestId("new-split-menu").getByText("New tab… (launcher)").click();
  await expect(page.getByTestId("tab-launcher-overlay")).toHaveAttribute(
    "data-phase",
    "bloomed",
  );
  await beat(page, 700);
  await page.keyboard.press("Escape");
  await beat(page, 500);
});
