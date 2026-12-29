/**
 * Demo: Grid terminal/webview surface polish, unified shortcut registry
 * (`Settings → Shortcuts`), and mobile bottom-bar parity (`just demo grid-surface-polish`).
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

test("grid terminal compose + find, webview empty prompt + zoom, shortcuts registry, and mobile parity", async ({
  page,
  request,
}, testInfo) => {
  const isMobileProject = testInfo.project.name === "mobile";

  const hostRes = await request.get("/api/grid/host");
  const hostBody = (await hostRes.json()) as { host: { rev: number } };
  const wsRes = await request.post("/api/grid/workspaces", {
    data: {
      expected_rev: hostBody.host.rev,
      slug: isMobileProject ? "polish-mob" : "polish-desk",
      name: isMobileProject ? "Polish Mobile" : "Polish Desktop",
      default_cwd: "/tmp",
      ephemeral: true,
    },
  });
  const ws = ((await wsRes.json()) as { workspace: { id: string; rev: number; slug: string } })
    .workspace;

  const tRes = await request.post(`/api/grid/workspaces/${ws.id}/tabs`, {
    data: {
      expected_rev: ws.rev,
      title: "Polish",
      surface: { kind: "terminal", title: "Shell", terminal: { cwd: "/tmp" } },
    },
  });
  const tBody = (await tRes.json()) as {
    workspace: { rev: number };
    tab: { id: string; focused_stack_id: string; layout: { active_surface_id: string } };
  };
  const termSurfaceId = tBody.tab.layout.active_surface_id;
  const stk1 = tBody.tab.focused_stack_id;

  await request.post(`/api/grid/workspaces/${ws.id}/surfaces/add`, {
    data: {
      expected_rev: tBody.workspace.rev,
      tab_id: tBody.tab.id,
      target_stack_id: stk1,
      split_dir: "h",
      split_after: true,
      surface: { kind: "webview", title: "Preview", webview: { url: "" } },
    },
  });

  if (!isMobileProject) {
    await page.goto(`/workspace/${ws.slug}/${tBody.tab.id}`);
    await expect(page.getByTestId("grid-webview-empty")).toBeVisible();
    await beat(page, 800);

    // Focus terminal stack and send via docked ComposeStrip
    const term = page.getByTestId(`grid-terminal-${termSurfaceId}`);
    await term.click();
    await expect(term).toHaveAttribute("data-is-owner", "true");
    const compose = page.getByTestId("compose-strip-input");
    await compose.fill("echo 'Docked Compose Ready'");
    await compose.press("Enter");
    await beat(page, 800);

    // Open terminal FindBar via TtyOverflowMenu
    await page.getByRole("button", { name: "More terminal actions" }).click();
    await page.getByRole("menuitem", { name: /Find in terminal/i }).click();
    await page.getByTestId("grid-find-bar").locator("input").fill("Docked Compose");
    await beat(page, 800);
    await page.keyboard.press("Escape");

    // Load a URL in the webview and open WebOverflowMenu zoom stepper
    const webInput = page.locator("[data-testid^='grid-webview-url-']").first();
    await webInput.fill("/present/@0/demo.html");
    await webInput.press("Enter");
    await beat(page, 600);
    await page
      .locator("[data-testid^='grid-webview-surface-']")
      .first()
      .getByRole("button", { name: "More actions" })
      .click();
    await page.getByRole("menuitem", { name: "Zoom in" }).click();
    await beat(page, 700);
    await page.keyboard.press("Escape");

    // Open Settings -> Shortcuts showing registered Grid actions
    await page.keyboard.press("ControlOrMeta+k");
    await page.getByRole("dialog").locator("input").fill("Settings: Open");
    await page.keyboard.press("Enter");
    await page.getByRole("dialog").getByRole("tab", { name: "Shortcuts" }).click();
    await page.getByRole("dialog").getByPlaceholder(/filter all shortcuts/i).fill("stack");
    await beat(page, 900);
    await page.keyboard.press("Escape");
    return;
  }

  // Mobile (375x812): single-row bottom bar with terminal keys + compose toggle + stack pills
  await page.addInitScript(() => {
    localStorage.setItem("hexokit-compose-strip", "false");
  });
  await page.goto(`/workspace/${ws.slug}/${tBody.tab.id}`);
  await page.getByTestId("grid-mobile-stack-pill-0").click();
  const term = page.getByTestId(`grid-terminal-${termSurfaceId}`);
  await expect(term).toHaveAttribute("data-is-owner", "true");
  await beat(page, 700);

  // Open Fn popup briefly
  await page.getByTestId("grid-mobile-stack-bar").getByRole("button", { name: "Function keys" }).click();
  await beat(page, 700);
  await page.getByRole("menuitem", { name: "Escape" }).click();

  // Open Compose via a▏ chip and send a line
  await page.getByTestId("grid-mobile-compose-toggle").click();
  await page.getByTestId("compose-strip-input").fill("echo 'Mobile Compose OK'");
  await page.getByTestId("compose-strip-send").click();
  await beat(page, 700);

  // Switch to Webview stack showing clean empty prompt
  await page.getByTestId("compose-strip-input").press("Escape");
  await page.getByTestId("grid-mobile-stack-pill-1").click();
  await expect(page.getByTestId("grid-webview-empty")).toBeVisible();
  await beat(page, 800);
});
