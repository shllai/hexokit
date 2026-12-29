/**
 * Demo: Electron Desktop Shell native `WebContentsView` (`runkitShell.web`)
 * mounted inside Grid `/workspace`'s `GridWebviewSurface`, recorded via ffmpeg
 * x11grab on the private Xvfb display (`just demo grid-surface-polish`).
 *
 * Shared setup:
 * - Starts an isolated spec-owned loopback HTTP stub serving a visually
 *   distinct teal page so the composited native guest layer is unmistakable.
 * - Cleans all Grid workspaces before and after the run on the isolated rig.
 */
import http from "node:http";
import type { ElectronApplication, Page } from "@playwright/test";
import { hostOrigins, viewTree, type ViewNode } from "../e2e/_shell";
import { READY_TIMEOUT, beat, expect, openPalette, pace, test } from "./_demo";

const GUEST_HTML = `<!doctype html><html><head><title>Grid Native Guest</title></head>
<body style="margin:0;background:#0f766e;color:#fff;display:flex;align-items:center;justify-content:center;height:100vh;font:700 38px/1.25 monospace;text-align:center">
GRID NATIVE<br/>WEBVIEW GUEST</body></html>`;

let guestPort = 0;
let stub: http.Server | undefined;

function guestUrl(): string {
  return `http://127.0.0.1:${guestPort}/`;
}

async function guestNode(app: ElectronApplication): Promise<ViewNode | null> {
  const tree = await viewTree(app);
  return tree.find((node) => node.url.startsWith(guestUrl())) ?? null;
}

async function pollGuest(
  app: ElectronApplication,
  pred: (node: ViewNode) => boolean,
): Promise<void> {
  await expect
    .poll(
      async () => {
        const node = await guestNode(app);
        return node !== null && pred(node);
      },
      { timeout: READY_TIMEOUT },
    )
    .toBe(true);
}

async function cleanGridWorkspaces(page: Page): Promise<void> {
  const origin = hostOrigins().a;
  const hostRes = await page.request.get(`${origin}/api/grid/host`);
  if (!hostRes.ok()) return;
  const hostBody = (await hostRes.json()) as {
    host?: { rev: number; workspace_order?: string[] };
  };
  let rev = hostBody.host?.rev ?? 0;
  for (const wsId of hostBody.host?.workspace_order ?? []) {
    const del = await page.request.post(`${origin}/api/grid/workspaces/${wsId}/delete`, {
      data: { expected_rev: rev, force: true },
    });
    if (del.ok()) {
      const b = (await del.json()) as { host?: { rev: number } };
      rev = b.host?.rev ?? rev + 1;
    }
  }
}

test.describe("grid-surface-polish shell demo", () => {
  test.beforeAll(async () => {
    const server = http.createServer((_req, res) => {
      res.setHeader("Content-Type", "text/html");
      res.end(GUEST_HTML);
    });
    stub = server;
    await new Promise<void>((resolve, reject) => {
      server.once("error", reject);
      server.listen(0, "127.0.0.1", () => resolve());
    });
    const addr = server.address();
    if (addr === null || typeof addr === "string") {
      throw new Error("guest stub bind returned no port");
    }
    guestPort = addr.port;
  });

  test.afterAll(async () => {
    const server = stub;
    if (server) await new Promise<void>((resolve) => server.close(() => resolve()));
  });

  test("GridWebviewSurface mounts native WebContentsView guest and hides cleanly under menus & palette", async ({
    app,
    hostPage,
  }) => {
    await cleanGridWorkspaces(hostPage);
    try {
      const origin = hostOrigins().a;
      const hostRes = await hostPage.request.get(`${origin}/api/grid/host`);
      const hostBody = (await hostRes.json()) as { host: { rev: number } };
      const wsRes = await hostPage.request.post(`${origin}/api/grid/workspaces`, {
        data: {
          expected_rev: hostBody.host.rev,
          slug: "shell-polish",
          name: "Shell Polish",
          default_cwd: "/tmp",
          ephemeral: true,
        },
      });
      const ws = (
        (await wsRes.json()) as { workspace: { id: string; rev: number; slug: string } }
      ).workspace;

      const tabRes = await hostPage.request.post(
        `${origin}/api/grid/workspaces/${ws.id}/tabs`,
        {
          data: {
            expected_rev: ws.rev,
            title: "NativeWeb",
            surface: { kind: "webview", title: "Native", webview: { url: guestUrl() } },
          },
        },
      );
      const tabBody = (await tabRes.json()) as { tab: { id: string } };

      await hostPage.goto(`${origin}/workspace/${ws.slug}/${tabBody.tab.id}`);
      await expect(hostPage.getByTestId("web-native-placeholder")).toBeVisible({
        timeout: READY_TIMEOUT,
      });

      // Composited native Chromium guest renders above the SPA
      await pollGuest(app, (n) => n.visible && n.bounds.width > 0);
      await beat(hostPage);

      // WebOverflowMenu occludes native guest cleanly while open
      await hostPage.getByRole("button", { name: "More actions" }).click();
      await pace(hostPage);
      await pollGuest(app, (n) => !n.visible);
      await beat(hostPage);

      await hostPage.keyboard.press("Escape");
      await pace(hostPage);
      await pollGuest(app, (n) => n.visible);
      await beat(hostPage);

      // Command palette occludes native guest cleanly
      const paletteInput = await openPalette(hostPage);
      await expect(paletteInput).toBeVisible();
      await pace(hostPage);
      await pollGuest(app, (n) => !n.visible);
      await beat(hostPage);

      await hostPage.keyboard.press("Escape");
      await expect(paletteInput).toBeHidden({ timeout: READY_TIMEOUT });
      await pollGuest(app, (n) => n.visible);
      await beat(hostPage);
    } finally {
      await cleanGridWorkspaces(hostPage);
    }
  });
});
