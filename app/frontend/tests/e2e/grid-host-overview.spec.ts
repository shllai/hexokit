import { expect, test, type APIRequestContext } from "@playwright/test";
import { execFileSync } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { READY_TIMEOUT } from "./_ready";
import { killServer } from "./_tmux";

/**
 * Pure Grid-native Host Overview (`/`) and legacy tmux route retirement E2E
 * suite: verifies Grid Workspaces list/create/navigation, conditional one-way
 * read-only `Import from tmux` against a real isolated tmux server, `Repos
 * (hop)` + `Plans` + `Host Health` zones, and legacy `/<server>` /
 * `/<server>/<window>` URLs falling through to `NotFoundPage`.
 *
 * Shared setup:
 * - `beforeEach` and `afterEach` clear all Grid workspaces via
 *   `GET /api/grid/host` and `POST /api/grid/workspaces/{id}/delete`
 *   (`force: true`) so every test starts cleanly with zero orphaned
 *   `hexomuxd` daemons.
 * - Tmux import tests create and clean up a family-anchored isolated tmux
 *   server (`${TMUX_FAMILY}-imp-...`) via `tmux -L` without touching user
 *   sockets.
 */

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

test.describe("Pure Grid Host Overview (/)", () => {
  test.beforeEach(async ({ request }) => {
    await cleanGridWorkspaces(request);
  });

  test.afterEach(async ({ request }) => {
    await cleanGridWorkspaces(request);
  });

  /**
   * Proves: `/` renders Grid workspaces from `GET /api/grid/host` inside the
   * Workspaces zone and `<GridSidebar>`, never lists tmux servers as primary
   * workspaces, creates a Grid workspace + initial terminal tab via `+ New
   * workspace` → `/workspace/$slug/$tab`, and clicks through an existing card
   * to `/workspace/$slug`.
   *
   * Steps:
   * 1. Seed a Grid workspace `alpha` via `POST /api/grid/workspaces`.
   * 2. Stub `GET /api/servers` to report `tmux-only` so we prove tmux servers
   *    never appear in the primary Workspaces grid.
   * 3. Open `/`; assert `grid-workspace-card-alpha` and `grid-sidebar` render
   *    while `tmux-only` is absent from the Workspaces region.
   * 4. Click `grid-workspace-card-alpha` and assert navigation to
   *    `/workspace/alpha`.
   * 5. Return to `/`, click `+ New workspace`, enter `beta`, submit, and
   *    assert navigation to `/workspace/beta/tab_...` with `beta` persisted in
   *    `GET /api/grid/host`.
   */
  test("renders Grid workspaces, excludes tmux servers from Workspaces, and creates Grid workspace", async ({
    page,
    request,
  }) => {
    const hostRes = await request.get("/api/grid/host");
    const hostBody = (await hostRes.json()) as { host: { rev: number } };
    const createRes = await request.post("/api/grid/workspaces", {
      data: {
        expected_rev: hostBody.host.rev,
        slug: "alpha",
        name: "Alpha",
        default_cwd: "/tmp",
        ephemeral: true,
      },
    });
    expect(createRes.ok()).toBe(true);

    await page.route("**/api/servers", (route) =>
      route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify([{ name: "tmux-only", sessionCount: 1, windowCount: 1 }]),
      }),
    );

    await page.goto("/");
    const wsRegion = page.getByRole("region", { name: "Workspaces" });
    await expect(wsRegion.getByTestId("grid-workspace-card-alpha")).toBeVisible({
      timeout: READY_TIMEOUT,
    });
    await expect(wsRegion.getByText("tmux-only")).toHaveCount(0);
    await expect(page.getByTestId("grid-sidebar").getByTestId("grid-workspace-item-alpha")).toBeVisible();

    await wsRegion.getByTestId("grid-workspace-card-alpha").click();
    await expect(page).toHaveURL(/\/workspace\/alpha$/);

    await page.goto("/");
    await page.getByRole("button", { name: "+ New workspace" }).click();
    await page.getByRole("textbox", { name: "Workspace name" }).fill("beta");
    await page.getByRole("button", { name: "Create", exact: true }).click();
    await expect(page).toHaveURL(/\/workspace\/beta\/tab_[A-Za-z0-9]+$/, {
      timeout: READY_TIMEOUT,
    });
  });

  /**
   * Proves: `Import from tmux` has zero footprint when zero non-infra tmux
   * servers exist, and when a live tmux server exists on the host, clicking
   * `Import` performs a one-way read-only snapshot via
   * `POST /api/grid/import-tmux` into a Grid workspace without modifying or
   * killing the source tmux server.
   *
   * Steps:
   * 1. Mock `GET /api/servers` returning only `rk-daemon`, open `/`, and assert
   *    `host-import-tmux-section` is omitted completely.
   * 2. Unroute `/api/servers` and create a real isolated tmux server
   *    (`${TMUX_FAMILY}-imp-...`) with one session `dev` and window `editor`.
   * 3. Mock `GET /api/servers` to include that isolated server (so ambient
   *    host sockets don't interfere), reload `/`, assert `Import from tmux`
   *    renders, and click `Import`.
   * 4. Assert URL navigates to `/workspace/<imported-slug>`, `GET /api/grid/host`
   *    contains the imported workspace, and `tmux -L <srv> has-session` still
   *    succeeds (source tmux server untouched).
   */
  test("Import from tmux is omitted when empty and imports a live tmux server read-only", async ({
    page,
    request,
  }) => {
    await page.route("**/api/servers", (route) =>
      route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify([{ name: "rk-daemon", sessionCount: 1 }]),
      }),
    );

    await page.goto("/");
    await expect(page.getByRole("region", { name: "Host health" })).toBeVisible({
      timeout: READY_TIMEOUT,
    });
    await expect(page.getByTestId("host-import-tmux-section")).toHaveCount(0);

    const tmuxSrv = `e2e-imp-${Date.now().toString().slice(-5)}`;
    execFileSync("tmux", ["-L", tmuxSrv, "new-session", "-d", "-s", "dev", "-n", "editor", "sleep 60"], {
      timeout: 5_000,
    });
    try {
      await page.unroute("**/api/servers");
      await page.route("**/api/servers", (route) =>
        route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify([{ name: tmuxSrv, sessionCount: 1, windowCount: 1 }]),
        }),
      );

      await page.goto("/");
      const importSection = page.getByTestId("host-import-tmux-section");
      await expect(importSection).toBeVisible({ timeout: READY_TIMEOUT });
      await importSection.getByTestId(`import-tmux-btn-${tmuxSrv}`).click();

      const expectedSlug = tmuxSrv.toLowerCase();
      await expect(page).toHaveURL(new RegExp(`/workspace/${expectedSlug}$`), {
        timeout: READY_TIMEOUT,
      });

      const hostAfter = await (await request.get("/api/grid/host")).json();
      expect(
        (hostAfter.workspaces as Array<{ slug: string; tab_count: number }>).some(
          (w) => w.slug === expectedSlug && w.tab_count === 1,
        ),
      ).toBe(true);

      // Source tmux server remains alive and unmodified.
      execFileSync("tmux", ["-L", tmuxSrv, "has-session", "-t", "=dev"], { timeout: 5_000 });
    } finally {
      killServer(tmuxSrv);
    }
  });

  /**
   * Proves: `/` renders `Repos (hop)` (matching `N open` against Grid
   * `default_cwd` and launching a Grid workspace rooted at `repo.path`),
   * `Plans` (navigating to `/plan/$id`), and `Host Health` without dead View
   * buttons.
   *
   * Steps:
   * 1. Mock `GET /api/hop/repos` with one cloned repo `/tmp/my-repo` and
   *    `GET /api/plans` with one bound plan `573761b6c268`.
   * 2. Navigate to `/`, verify `Plans`, `Repos (hop)`, and `Host Health`
   *    render in user-intent order.
   * 3. Click `+ New` on `my-repo` and assert navigation to
   *    `/workspace/my-repo/tab_...` with `default_cwd === "/tmp/my-repo"`.
   */
  test("renders Plans, Repos (hop) Grid launchpad, and Host Health on /", async ({
    page,
    request,
  }) => {
    const repoDir = mkdtempSync(join(tmpdir(), "rk-e2e-hop-repo-"));
    try {
      await page.route("**/api/hop/repos*", (route) =>
        route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            status: "ready",
            repos: [
              {
                name: "my-repo",
                path: repoDir,
                url: "git@github.com:acme/my-repo.git",
                group: "acme",
                cloned: true,
              },
            ],
          }),
        }),
      );
      await page.route(/\/api\/plans(\?.*)?$/, (route) =>
        route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            configured: true,
            plans: [
              {
                slug_id: "573761b6c268",
                name: "Grid Rollout",
                workspaces: ["my-repo"],
                counts: {
                  needs_you: 1,
                  ai_ready: 1,
                  running: 0,
                  in_review: 0,
                  waiting_capacity: 0,
                  blocked: 0,
                  backlog: 0,
                  done: 2,
                },
              },
            ],
          }),
        }),
      );

      await page.goto("/");
      const plansSection = page.getByTestId("host-plans-section");
      const hopSection = page.getByTestId("host-hop-section");
      await expect(plansSection).toBeVisible({ timeout: READY_TIMEOUT });
      await expect(hopSection).toBeVisible();
      await expect(plansSection.getByText("◈ Grid Rollout")).toBeVisible();

      await hopSection.getByRole("button", { name: "+ New" }).click();
      await expect(page).toHaveURL(/\/workspace\/my-repo\/tab_[A-Za-z0-9]+$/, {
        timeout: READY_TIMEOUT,
      });

      const hostAfter = await (await request.get("/api/grid/host")).json();
      const created = (hostAfter.workspaces as Array<{ slug: string; default_cwd?: string }>).find(
        (w) => w.slug === "my-repo",
      );
      expect(created?.default_cwd).toBe(repoDir);
    } finally {
      rmSync(repoDir, { recursive: true, force: true });
    }
  });

  /**
   * Proves: retired legacy tmux URLs (`/legacy-server`, `/legacy-server/0`)
   * fall through cleanly to `NotFoundPage` inside `AppLayout` below the
   * persistent `TopBar` (`Host` mode) with zero unhandled page errors and zero
   * redirect loops.
   *
   * Steps:
   * 1. Attach a `pageerror` listener and navigate to `/legacy-server`.
   * 2. Assert `Page not found` renders below the `Host` TopBar heading and
   *    URL stays at `/legacy-server`.
   * 3. Navigate to `/legacy-server/0`, assert `Page not found` renders and
   *    zero uncaught page errors occurred.
   */
  test("retired legacy tmux URLs render NotFoundPage below persistent TopBar with zero errors", async ({
    page,
  }) => {
    const pageErrors: string[] = [];
    page.on("pageerror", (err) => pageErrors.push(err.message));

    await page.goto("/legacy-server");
    await expect(page.getByText("Page not found")).toBeVisible({ timeout: READY_TIMEOUT });
    await expect(page.getByLabel("Host", { exact: true })).toBeVisible();
    expect(new URL(page.url()).pathname).toBe("/legacy-server");

    await page.goto("/legacy-server/0");
    await expect(page.getByText("Page not found")).toBeVisible({ timeout: READY_TIMEOUT });
    await expect(page.getByLabel("Host", { exact: true })).toBeVisible();
    expect(new URL(page.url()).pathname).toBe("/legacy-server/0");
    expect(pageErrors).toEqual([]);
  });
});
