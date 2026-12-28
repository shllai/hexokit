/**
 * Demo: Mixed-surface Grid workspace UI (`/workspace/$workspace/$tab`) wired to live
 * `gridstore`, real isolated `hexomuxd`, and `<GridTerminal>` over
 * `/ws/grid/terminals` — showcasing empty workspace -> webview -> mixed split
 * stacks (Terminal, Webview, VS Code, GUI), Smart Close detach & re-attach,
 * Command Palette parity, and Mobile Single Active Stack + Pill Bar (`just demo grid-workspace`).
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

test("mixed-surface grid workspace stacks, splits, smart close, and mobile pill switcher", async ({
  page,
  request,
}, testInfo) => {
  const isMobileProject = testInfo.project.name === "mobile";

  if (!isMobileProject) {
    // Desktop narrative: Empty Host -> Empty Workspace -> Webview -> Mixed Splits & Smart Close
    await page.goto("/workspace");
    await expect(page.getByTestId("grid-empty-host")).toBeVisible();
    await page.getByTestId("grid-empty-host-name").fill("Grid Demo");
    await page.getByTestId("grid-empty-host-slug").fill("grid-demo");
    await page.getByTestId("grid-empty-host-submit").click();

    await expect(page.getByTestId("grid-empty-workspace")).toBeVisible();
    await beat(page, 700);

    // Seed mixed split tab alongside the empty workspace tour
    const hostRes = await request.get("/api/grid/host");
    const hostBody = (await hostRes.json()) as {
      workspaces: Array<{ id: string; rev: number }>;
    };
    const ws = hostBody.workspaces[0];

    const tabRes = await request.post(`/api/grid/workspaces/${ws.id}/tabs`, {
      data: {
        expected_rev: ws.rev,
        title: "Workspace",
        surface: { kind: "terminal", title: "Shell", terminal: { cwd: "/tmp" } },
      },
    });
    const tabBody = (await tabRes.json()) as {
      workspace: { rev: number };
      tab: { id: string; focused_stack_id: string; layout: { active_surface_id: string } };
    };
    const sfcTerm = tabBody.tab.layout.active_surface_id;
    const stk1 = tabBody.tab.focused_stack_id;

    const webRes = await request.post(`/api/grid/workspaces/${ws.id}/surfaces/add`, {
      data: {
        expected_rev: tabBody.workspace.rev,
        tab_id: tabBody.tab.id,
        target_stack_id: stk1,
        split_dir: "h",
        split_after: true,
        surface: { kind: "webview", title: "Docs", webview: { url: "/present/@0/docs.html" } },
      },
    });
    const webBody = (await webRes.json()) as {
      workspace: {
        rev: number;
        tabs: Record<string, { layout: { children: Array<{ id: string }> } }>;
      };
    };
    const stk2 = webBody.workspace.tabs[tabBody.tab.id].layout.children[1].id;

    await request.post(`/api/grid/workspaces/${ws.id}/surfaces/add`, {
      data: {
        expected_rev: webBody.workspace.rev,
        tab_id: tabBody.tab.id,
        target_stack_id: stk2,
        surface: { kind: "vscode", title: "Code", vscode: { folder: "/tmp" } },
      },
    });

    await page.goto(`/workspace/grid-demo/${tabBody.tab.id}`);
    const term = page.getByTestId(`grid-terminal-${sfcTerm}`);
    await term.click();
    await expect(term).toHaveAttribute("data-is-owner", "true");
    await page.keyboard.type("echo 'Grid Mixed-Surface Demo Ready'");
    await page.keyboard.press("Enter");
    await beat(page, 900);

    // Maximize and restore Stack 1
    await page.getByTestId(`grid-stack-maximize-${stk1}`).click();
    await beat(page, 600);
    await page.keyboard.press("Escape");
    await beat(page, 500);

    // Smart Close detach -> re-attach
    await page.getByTestId(`grid-stack-close-${stk1}`).click();
    await expect(page.getByTestId("grid-detached-tray")).toBeVisible();
    await beat(page, 600);
    await page
      .getByTestId("grid-detached-tray")
      .locator("[data-testid^='grid-attach-btn-']")
      .first()
      .click();
    await beat(page, 700);

    // Open Command Palette showing Grid actions
    await page.keyboard.press("ControlOrMeta+k");
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.getByRole("dialog").locator("input").fill("Grid:");
    await beat(page, 900);
    await page.keyboard.press("Escape");
    return;
  }

  // Mobile narrative (375x812): Single Active Stack + Bottom Pill Switcher + Slide-Over Drawer
  const hostRes = await request.get("/api/grid/host");
  const hostBody = (await hostRes.json()) as { host: { rev: number } };
  const wsRes = await request.post("/api/grid/workspaces", {
    data: {
      expected_rev: hostBody.host.rev,
      slug: "mob-demo",
      name: "Mobile Demo",
      default_cwd: "/tmp",
      ephemeral: true,
    },
  });
  const wsBody = (await wsRes.json()) as { workspace: { id: string; rev: number } };
  const ws = wsBody.workspace;

  const tRes = await request.post(`/api/grid/workspaces/${ws.id}/tabs`, {
    data: {
      expected_rev: ws.rev,
      title: "Mobile",
      surface: { kind: "terminal", title: "Shell", terminal: { cwd: "/tmp" } },
    },
  });
  const tBody = (await tRes.json()) as {
    workspace: { rev: number };
    tab: { id: string; focused_stack_id: string };
  };
  await request.post(`/api/grid/workspaces/${ws.id}/surfaces/add`, {
    data: {
      expected_rev: tBody.workspace.rev,
      tab_id: tBody.tab.id,
      target_stack_id: tBody.tab.focused_stack_id,
      split_dir: "h",
      split_after: true,
      surface: { kind: "webview", title: "Docs", webview: { url: "/present/@0/docs.html" } },
    },
  });

  await page.goto(`/workspace/mob-demo/${tBody.tab.id}`);
  await expect(page.getByTestId("grid-mobile-single-stack")).toBeVisible();
  await expect(page.getByTestId("grid-mobile-stack-bar")).toBeVisible();
  await beat(page, 700);

  // Switch stacks via bottom Pill Bar
  await page.getByTestId("grid-mobile-stack-pill-1").click();
  await beat(page, 700);
  await page.getByTestId("grid-mobile-stack-pill-0").click();
  await beat(page, 700);

  // Toggle mobile sidebar drawer below TopBar
  const navToggle = page.getByRole("button", { name: "Toggle navigation" }).first();
  await navToggle.click();
  await expect(page.getByTestId("grid-sidebar")).toBeVisible();
  await beat(page, 800);
  await navToggle.click();
  await beat(page, 500);
});
