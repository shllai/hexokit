import { test, expect, type Page } from "@playwright/test";
import { mockStateSocket } from "./_state-socket-mock";

// Fully-mocked spec (same technique as top-bar-refresh.spec.ts): the server
// list is injected via page.route and the sessions payload via the state-socket
// mock, so no live tmux backend is needed.
//
// Regression coverage for the persistent TopBar: the bar mounts ONCE in the
// persistent root layout (`AppLayout`, above the router `<Outlet>`) rather
// than separate per-page copies. This asserts the user-facing outcomes
// of that lift:
//   1. The bar is present (its brand link visible) immediately after each
//      CLIENT-SIDE cross-route navigation settles — it is not torn down and
//      rebuilt as a blank between pages (the old "navbar reload" flicker).
//   2. Its center heading is route-derived and updates per route — Host →
//      `Workspace <server>` → back to Host.
//   3. On a retired board route (`/board/work`) or unmatched route
//      (`/board/x/y`), `NotFoundPage` renders below the bar and the bar falls
//      back to the minimal `host` heading.
//
// Shared setup: `beforeEach` installs the routes. `**/api/servers` returns
// two servers (`default` with one session and `defaultWindowId: "@1"`, `spare`
// with zero — two clickable Host-page tiles); the state socket (mockStateSocket)
// carries a per-server payload (`sessionsByServer`: `default` gets session
// `dev` with a single active window `@1` "feature-work", `spare` gets `[]`); `**/api/windows/*/select*`
// fulfills `{ ok: true }` so window-selection POSTs during nav don't error;
// the `/ws/terminals` mux WebSocket is stubbed so any terminal pane mounts
// without a backend.

const SERVER = "default";
const EMPTY_SERVER = "spare";

const sessionsPayload = JSON.stringify([
  {
    name: "dev",
    windows: [
      {
        windowId: "@1",
        index: 0,
        name: "feature-work",
        worktreePath: "/tmp/wt",
        activity: "active",
        isActiveWindow: true,
        activityTimestamp: 0,
      },
    ],
  },
]);

async function mockBackend(page: Page): Promise<void> {
  await page.routeWebSocket(/\/ws\/terminals/, () => {
    /* accept, send nothing */
  });
  await page.route("**/api/windows/*/select*", (route) =>
    route.fulfill({ status: 200, contentType: "application/json", body: '{"ok":true}' }),
  );
  await page.route("**/api/servers", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify([
        { name: SERVER, sessionCount: 1, windowCount: 1, defaultWindowId: "@1" },
        { name: EMPTY_SERVER, sessionCount: 0, windowCount: 0 },
      ]),
    }),
  );
  await mockStateSocket(page, {
    sessions: sessionsPayload,
    sessionsByServer: { [SERVER]: sessionsPayload, [EMPTY_SERVER]: "[]" },
  });
}

// The brand link is the always-present bar element on every mode — its
// continuous visibility across navigation is the proxy for "the bar never
// blanks out". Its POSITION is state-dependent: on desktop routes with the
// sidebar open it is the sidebar head's anchor over the bar's left end;
// otherwise it is the breadcrumb nav's root crumb. Selecting by label keeps
// this helper true in both positions.
const brand = (page: Page) => page.getByLabel("HexoKit home");

test.describe("TopBar persistence across routes (260707-4vq2)", () => {
  test.beforeEach(async ({ page }) => {
    await mockBackend(page);
  });

  /**
   * Proves: across Host → Workspace → Host navigation, the
   * persistent top bar remains present (its brand link visible after every
   * hop) and its route-derived center heading updates to the correct page
   * each time.
   *
   * Steps:
   * 1. `goto("/")`; assert the solo `Host` heading and the `HexoKit home`
   *    brand link are visible.
   * 2. Click the `spare` server tile; assert URL `/spare`, heading
   *    `Workspace spare`, brand link visible, and the previous `Host`
   *    heading is gone.
   * 3. Click the `HexoKit home` brand link; assert URL `/` and `Host` heading.
   */
  test("the persistent bar stays present and its heading updates across / → /$server → /", async ({
    page,
  }) => {
    await page.goto("/");
    await expect(page.getByLabel("Host", { exact: true })).toBeVisible({ timeout: 10_000 });
    await expect(brand(page)).toBeVisible();

    await page
      .getByRole("region", { name: "Workspaces" })
      .getByRole("button", { name: EMPTY_SERVER, exact: false })
      .first()
      .click();
    await expect(page).toHaveURL(new RegExp(`/${EMPTY_SERVER}$`));
    await expect(page.getByLabel(`Workspace ${EMPTY_SERVER}`)).toBeVisible();
    await expect(brand(page)).toBeVisible();
    await expect(page.getByLabel("Host", { exact: true })).toHaveCount(0);

    await brand(page).click();
    await expect(page).toHaveURL(/\/$/);
    await expect(page.getByLabel("Host", { exact: true })).toBeVisible();
    await expect(brand(page)).toBeVisible();
    await expect(page.getByLabel(`Workspace ${EMPTY_SERVER}`)).toHaveCount(0);
  });

  /**
   * Proves: the switch counterpart of hop 1 — a Host-page server tile for a
   * server that HAS windows resolves a landing window and navigates to the
   * terminal route, instead of dropping the user on the session-tiles
   * overview. This is the behavior that makes hop 1 use `spare`, so the two
   * tests pin both halves of the switch contract.
   *
   * Steps:
   * 1. `goto("/")`; assert the solo `Host` heading is visible.
   * 2. Click the `default` server tile (scoped to the "Workspaces"
   *    region).
   * 3. Assert URL `/default/1` (the window id `@1` minus its `@`), the
   *    brand link is still visible, and there is NO `Workspace default`
   *    heading (count 0 — the bar is in terminal mode, not server mode).
   */
  test("a Host-page tile for a server with windows switches into that server's window", async ({
    page,
  }) => {
    // The switch counterpart of hop 1. SERVER has session `dev` with the active
    // window `@1`, so the tile resolves a landing window and navigates to the
    // terminal route — the bar follows with the `Window` heading rather than
    // `Workspace`. The URL segment is the window id minus its `@`.
    await page.goto("/");
    await expect(page.getByLabel("Host", { exact: true })).toBeVisible({ timeout: 10_000 });

    await page
      .getByRole("region", { name: "Workspaces" })
      .getByRole("button", { name: SERVER, exact: false })
      .first()
      .click();
    await expect(page).toHaveURL(new RegExp(`/${SERVER}/1$`));
    await expect(brand(page)).toBeVisible();
    // Terminal mode, not the session-tiles overview.
    await expect(page.getByLabel(`Workspace ${SERVER}`)).toHaveCount(0);
  });

  /**
   * Proves: retired `/board/work` and unmatched `/board/x/y` both render
   * `NotFoundPage` below the persistent bar with the minimal `host` fallback
   * heading and zero board chrome.
   *
   * Steps:
   * 1. `goto("/board/work")`; assert `Page not found`, `Host` fallback heading,
   *    and brand link are visible with no `Board` heading.
   * 2. `goto("/board/x/y")`; assert `Page not found` and `Host` heading.
   */
  test("retired board route and unmatched route render NotFoundPage with minimal host heading", async ({
    page,
  }) => {
    await page.goto("/board/work");
    await expect(page.getByText("Page not found")).toBeVisible({ timeout: 10_000 });
    await expect(page.getByLabel("Host", { exact: true })).toBeVisible();
    await expect(brand(page)).toBeVisible();
    await expect(page.getByLabel("Board work")).toHaveCount(0);

    await page.goto("/board/x/y");
    await expect(page.getByText("Page not found")).toBeVisible({ timeout: 10_000 });
    await expect(page.getByLabel("Host", { exact: true })).toBeVisible();
    await expect(brand(page)).toBeVisible();
    await expect(page.getByLabel("Board x")).toHaveCount(0);
  });
});
