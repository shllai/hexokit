import { expect, test, type APIRequestContext, type Page } from "@playwright/test";

/**
 * End-to-end verification of Grid terminal/webview surface chrome parity,
 * unified keybinding registry integration (`Settings → Shortcuts`), and mobile
 * bottom-bar parity on `/workspace`.
 *
 * Shared setup:
 * - `beforeEach` and `afterEach` clear all existing Grid workspaces via
 *   `GET /api/grid/host` and `POST /api/grid/workspaces/{id}/delete`
 *   (`force: true`) so each test runs against an isolated workspace store and
 *   leaves zero stray `hexomuxd` processes on the throwaway rig.
 * - Tests seed workspaces/tabs directly through `/api/grid/*` against real
 *   `hexomuxd` PTYs and `/ws/grid/terminals` HMXP v1 streams.
 * - Mobile test creates a `375×812` context with `hasTouch: true` so
 *   `(pointer: coarse)` media queries and touch-target sizing activate.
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

async function seedWorkspace(
  request: APIRequestContext,
  slug: string,
  name: string,
): Promise<{ id: string; rev: number; slug: string }> {
  const hostRes = await request.get("/api/grid/host");
  const hostBody = (await hostRes.json()) as { host: { rev: number } };
  const wsRes = await request.post("/api/grid/workspaces", {
    data: {
      expected_rev: hostBody.host.rev,
      slug,
      name,
      default_cwd: "/tmp",
      ephemeral: true,
    },
  });
  expect(wsRes.ok()).toBe(true);
  const wsBody = (await wsRes.json()) as {
    workspace: { id: string; rev: number; slug: string };
  };
  return wsBody.workspace;
}

async function seedTab(
  request: APIRequestContext,
  wsId: string,
  rev: number,
  title: string,
  surface: Record<string, unknown>,
): Promise<{
  rev: number;
  tabId: string;
  stackId: string;
  surfaceId: string;
}> {
  const res = await request.post(`/api/grid/workspaces/${wsId}/tabs`, {
    data: { expected_rev: rev, title, surface },
  });
  expect(res.ok()).toBe(true);
  const body = (await res.json()) as {
    workspace: { rev: number };
    tab: { id: string; focused_stack_id: string; layout: { active_surface_id: string } };
  };
  return {
    rev: body.workspace.rev,
    tabId: body.tab.id,
    stackId: body.tab.focused_stack_id,
    surfaceId: body.tab.layout.active_surface_id,
  };
}

async function addSurfaceApi(
  request: APIRequestContext,
  wsId: string,
  rev: number,
  tabId: string,
  opts: {
    target_stack_id?: string;
    split_dir?: "h" | "v";
    split_after?: boolean;
    surface: Record<string, unknown>;
  },
): Promise<{ rev: number; surfaceId: string }> {
  const res = await request.post(`/api/grid/workspaces/${wsId}/surfaces/add`, {
    data: { expected_rev: rev, tab_id: tabId, ...opts },
  });
  expect(res.ok()).toBe(true);
  const body = (await res.json()) as {
    workspace: { rev: number };
    surface: { id: string };
  };
  return { rev: body.workspace.rev, surfaceId: body.surface.id };
}

test.describe("Grid Surface Polish, Keybinding Registry & Mobile Parity", () => {
  test.beforeEach(async ({ request }) => {
    await cleanGridWorkspaces(request);
  });

  test.afterEach(async ({ request }) => {
    await cleanGridWorkspaces(request);
  });

  /**
   * Proves: Focused live Grid terminals expose the docked `ComposeStrip` (send
   * and `Alt+Enter` insert without sending) alongside `TtyOverflowMenu` opening
   * the terminal `FindBar`.
   *
   * Steps:
   * 1. Seed a workspace with a live terminal tab and navigate to `/workspace/<slug>/<tab>`.
   * 2. Wait for `data-is-owner="true"` and verify `[data-testid="compose-strip-input"]`
   *    is visible inside the terminal surface.
   * 3. Type `echo E2E_INSERT_ONLY` and press `Alt+Enter` to stage via bracketed paste
   *    without executing, then clear and press `Enter` on `echo E2E_COMPOSE_SEND` to
   *    submit and verify output in `grid-accessible-layer`.
   * 4. Open `More terminal actions` (`TtyOverflowMenu`), click `Find in terminal`,
   *    search for `E2E_COMPOSE_SEND`, and assert a match is found.
   */
  test("docked ComposeStrip sends/inserts to live Grid terminal and TtyOverflowMenu opens FindBar", async ({
    page,
    request,
  }) => {
    test.setTimeout(25_000);
    const ws = await seedWorkspace(request, "compose-ws", "Compose WS");
    const t1 = await seedTab(request, ws.id, ws.rev, "Shell", {
      kind: "terminal",
      title: "Shell",
      terminal: { cwd: "/tmp" },
    });

    await page.goto(`/workspace/${ws.slug}/${t1.tabId}`);
    const term = page.getByTestId(`grid-terminal-${t1.surfaceId}`);
    await expect(term).toHaveAttribute("data-is-owner", "true");

    const composeInput = page.getByTestId("compose-strip-input");
    await expect(composeInput).toBeVisible();

    // Alt+Enter inserts without executing
    await composeInput.fill("echo E2E_INSERT_ONLY");
    await composeInput.press("Alt+Enter");
    await expect(composeInput).toHaveValue("");
    await expect(term.getByTestId("grid-accessible-layer")).toContainText("E2E_INSERT_ONLY");
    // Clear staged line with Ctrl+C and send a real command via Enter
    await term.click();
    await page.keyboard.press("Control+c");

    await composeInput.fill("echo E2E_COMPOSE_SEND");
    await composeInput.press("Enter");
    await expect(composeInput).toHaveValue("");
    await expect(term.getByTestId("grid-accessible-layer")).toContainText("E2E_COMPOSE_SEND");

    // TtyOverflowMenu opens FindBar inside GridTerminal
    await page.getByRole("button", { name: "More terminal actions" }).click();
    await page.getByRole("menuitem", { name: /Find in terminal/i }).click();
    const findBar = page.getByTestId("grid-find-bar");
    await expect(findBar).toBeVisible();
    await findBar.locator("input").fill("E2E_COMPOSE_SEND");
    await expect(findBar).toContainText(/\d+\/\d+/);
  });

  /**
   * Proves: OSC 8 hyperlinks in a live Grid terminal render a clamped
   * `<TerminalLinkCard>` on hover and follow the single-open click model
   * (internal opens once inside a Grid webview without spawning a browser popup).
   *
   * Steps:
   * 1. Seed a workspace with a live terminal tab and navigate to it.
   * 2. Print an OSC 8 hyperlink (`https://docs.example.test/guide`) in the live shell.
   * 3. Hover over the rendered link cell to reveal `[data-testid="terminal-link-card"]`
   *    clamped inside the terminal container, then click `Web tile` (`terminal-link-open-internal`).
   * 4. Assert zero popups were opened and a new Grid webview surface mounted with
   *    the link URL.
   */
  test("terminal OSC 8 link shows clamped TerminalLinkCard and opens internal links once in Grid webview", async ({
    page,
    request,
  }) => {
    test.setTimeout(25_000);
    const ws = await seedWorkspace(request, "link-ws", "Link WS");
    const t1 = await seedTab(request, ws.id, ws.rev, "Links", {
      kind: "terminal",
      title: "Links",
      terminal: { cwd: "/tmp" },
    });

    await page.goto(`/workspace/${ws.slug}/${t1.tabId}`);
    const term = page.getByTestId(`grid-terminal-${t1.surfaceId}`);
    await expect(term).toHaveAttribute("data-is-owner", "true");

    await term.click();
    await page.keyboard.type(
      `printf '\\033[H\\033[2J\\e]8;;https://docs.example.test/guide\\e\\\\OPEN_GUIDE\\e]8;;\\e\\\\\\n'`,
    );
    await page.keyboard.press("Enter");
    await expect(term.getByTestId("grid-accessible-layer")).toContainText("OPEN_GUIDE");

    // Hover over the viewport where the link text is rendered
    const viewport = term.getByTestId("grid-terminal-viewport");
    const vpBox = await viewport.boundingBox();
    expect(vpBox).toBeTruthy();

    let cardVisible = false;
    for (let pass = 0; pass < 3 && !cardVisible; pass++) {
      for (let row = 0; row < 12 && !cardVisible; row++) {
        await page.mouse.move(vpBox!.x + 24, vpBox!.y + 8 + row * 14);
        cardVisible = await page
          .getByTestId("terminal-link-card")
          .isVisible()
          .catch(() => false);
      }
      if (!cardVisible) await page.waitForTimeout(150);
    }
    expect(cardVisible).toBe(true);

    let popupCount = 0;
    page.on("popup", () => {
      popupCount++;
    });

    await page.getByTestId("terminal-link-open-internal").click();
    await expect(page.locator("[data-testid^='grid-webview-surface-']")).toBeVisible();
    await expect(
      page.locator("[data-testid^='grid-webview-url-']"),
    ).toHaveValue("docs.example.test/guide");
    expect(popupCount).toBe(0);
  });

  /**
   * Proves: Grid stack/surface bindings appear in `Settings → Shortcuts`, honor
   * `localStorage["hexokit-keybindings"]` user overrides on `/workspace`, and
   * legacy ad-hoc `Alt+*` chords no longer trigger Grid actions.
   *
   * Steps:
   * 1. Seed a workspace with 2 split stacks and navigate to `/workspace/<slug>/<tab>`.
   * 2. Open Command Palette (`ControlOrMeta+k`), open `Settings`, switch to the
   *    `Shortcuts` tab, and verify `Focus previous stack` and `Maximize / restore stack`
   *    are listed under `TERMINAL`.
   * 3. Rebind `Maximize / restore stack` (`grid-toggle-maximize`) in
   *    `localStorage["hexokit-keybindings"]` to `Shift+Control+KeyU` and reload.
   * 4. Press legacy `Alt+KeyM` and assert maximize does NOT trigger; press
   *    `Shift+Control+KeyU` and assert the stack maximizes, then `Escape` restores.
   */
  test("Settings → Shortcuts lists Grid bindings, honors overrides, and retires legacy Alt+* chords", async ({
    page,
    request,
  }) => {
    test.setTimeout(25_000);
    const ws = await seedWorkspace(request, "keys-ws", "Keys WS");
    const t1 = await seedTab(request, ws.id, ws.rev, "Keys", {
      kind: "webview",
      title: "Web 1",
      webview: { url: "/present/@0/k1.html" },
    });
    await addSurfaceApi(request, ws.id, t1.rev, t1.tabId, {
      target_stack_id: t1.stackId,
      split_dir: "h",
      split_after: true,
      surface: { kind: "webview", title: "Web 2", webview: { url: "/present/@0/k2.html" } },
    });

    await page.goto(`/workspace/${ws.slug}/${t1.tabId}`);
    await expect(page.getByTestId("grid-stage")).toBeVisible();

    // Open Settings -> Shortcuts via Command Palette
    await page.keyboard.press("ControlOrMeta+k");
    const palette = page.getByRole("dialog");
    await palette.locator("input").fill("Settings: Open");
    await page.keyboard.press("Enter");

    const settingsDialog = page.getByRole("dialog");
    await expect(settingsDialog).toBeVisible();
    await settingsDialog.getByRole("tab", { name: "Shortcuts" }).click();

    const panel = page.getByTestId("settings-shortcuts-panel");
    await expect(panel).toContainText("Focus previous stack");
    await expect(panel).toContainText("Maximize / restore stack");
    await expect(panel).toContainText("Terminate surface");
    await page.keyboard.press("Escape");

    // Persist a user override for grid-toggle-maximize
    await page.evaluate(() => {
      localStorage.setItem(
        "hexokit-keybindings",
        JSON.stringify({ "grid-toggle-maximize": { code: "KeyU", tier: "shifted" } }),
      );
    });
    await page.reload();
    await expect(page.getByTestId("grid-stage")).toBeVisible();

    // Legacy Alt+M is retired
    await page.keyboard.press("Alt+KeyM");
    await expect(page.getByTestId("grid-maximized-stage")).toHaveCount(0);

    // User override Shift+Control+KeyU maximizes; Escape restores
    await page.keyboard.press("Shift+Control+KeyU");
    await expect(page.getByTestId("grid-maximized-stage")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("grid-maximized-stage")).toHaveCount(0);
  });

  /**
   * Proves: Newly created webview surfaces open on a clean empty/address prompt
   * (`[data-testid="grid-webview-empty"]`) instead of `https://example.com` or
   * a red unreachable error, render `main`'s SVG URL bar + `webKindChip` +
   * `WebOverflowMenu` zoom stepper + `FindBar`, and select `WebFrameNative`
   * when `runkitShell.web` is present.
   *
   * Steps:
   * 1. Seed an empty workspace and create a new Webview tab via `+ Webview`.
   * 2. Verify `[data-testid="grid-webview-empty"]` is visible, zero literal
   *    `◀`/`▶` glyphs render, and the URL input is empty (not `https://example.com`).
   * 3. Enter `/present/@0/demo.html` in the URL input and press Enter; verify
   *    `web-kind-chip` displays `present`, `iframe` mounts with `data-web-engine="iframe"`,
   *    and opening `More actions` (`WebOverflowMenu`) lets `Zoom in` render
   *    `[data-testid="web-zoom-chip"]` (`110%`).
   * 4. Inject a complete `window.runkitShell.web` stub before navigation and
   *    verify `GridWebviewSurface` switches to `data-web-engine="native"`.
   */
  test("webview renders clean empty prompt, SVG URL-bar diet with zoom menu, and native engine selection", async ({
    page,
    request,
  }) => {
    test.setTimeout(25_000);
    const ws = await seedWorkspace(request, "web-polish-ws", "Web Polish");
    await page.goto(`/workspace/${ws.slug}`);
    await expect(page.getByTestId("grid-empty-workspace")).toBeVisible();

    await page.getByTestId("grid-empty-ws-new-webview").click();
    const webPane = page.locator("[data-testid^='grid-webview-surface-']").first();
    await expect(webPane).toBeVisible();
    await expect(webPane).toHaveAttribute("data-web-engine", "iframe");
    await expect(webPane.getByTestId("grid-webview-empty")).toBeVisible();
    await expect(webPane.getByTestId("grid-surface-overlay")).toHaveCount(0);
    await expect(webPane.locator("button:has-text('◀')")).toHaveCount(0);
    await expect(webPane.locator("button:has-text('▶')")).toHaveCount(0);

    const urlInput = webPane.locator("[data-testid^='grid-webview-url-']");
    await expect(urlInput).toHaveValue("");

    await urlInput.fill("/present/@0/demo.html");
    await urlInput.press("Enter");

    await expect(webPane.getByTestId("web-kind-chip")).toHaveText("present");
    await expect(webPane.locator("iframe")).toHaveCount(1);

    // WebOverflowMenu zoom stepper -> web-zoom-chip appears
    await webPane.getByRole("button", { name: "More actions" }).click();
    await expect(page.getByTestId("web-overflow-menu")).toBeVisible();
    await page.getByRole("menuitem", { name: "Zoom in" }).click();
    await expect(webPane.getByTestId("web-zoom-chip")).toHaveText("110%");
    await page.keyboard.press("Escape");

    // Verify native engine selection when runkitShell.web is injected
    await page.addInitScript(() => {
      (window as unknown as { runkitShell?: unknown }).runkitShell = {
        web: {
          create: async () => true,
          destroy: async () => {},
          bounds: async () => {},
          visible: async () => {},
          load: async () => {},
          reload: async () => {},
          back: async () => {},
          forward: async () => {},
          find: async () => {},
          stopFind: async () => {},
          zoom: async () => {},
          chords: async () => {},
          devtools: async () => {},
          onEvent: () => () => {},
        },
        desktop: { version: "1.0.0" },
      };
    });
    await page.reload();
    await expect(
      page.locator("[data-testid^='grid-webview-surface-']").first(),
    ).toHaveAttribute("data-web-engine", "native");
  });

  /**
   * Proves: At `375×812` with coarse pointer (`hasTouch: true`), `GridMobileStackBar`
   * keeps all controls in a single row with zero horizontal page overflow, meets
   * the `>= 36px` touch-target floor, opens the `Fn▴` popup, toggles compose via
   * `a▏`, and yields the terminal key toolbar while compose has focus.
   *
   * Steps:
   * 1. Seed a workspace with 2 split stacks (live Terminal + Webview).
   * 2. Open a `375×812` `hasTouch: true` context with compose initially off
   *    (`hexokit-compose-strip: "false"`) and navigate to the tab.
   * 3. Assert `document.documentElement.scrollWidth <= 375`, `Terminal keys`
   *    toolbar is visible on one row, and touch targets are `>= 36px`.
   * 4. Tap `F▴` to open `grid-mobile-fn-menu`, tap `Esc`, then tap `a▏`
   *    (`grid-mobile-compose-toggle`) to open and focus Compose, verifying the
   *    terminal key toolbar yields while compose owns focus.
   */
  test("mobile (375x812 coarse) bottom bar stays single-row with 36px+ touch targets and compose-focus yield", async ({
    browser,
    request,
  }) => {
    test.setTimeout(25_000);
    const ws = await seedWorkspace(request, "mob-polish-ws", "Mobile Polish");
    const t1 = await seedTab(request, ws.id, ws.rev, "MobTab", {
      kind: "terminal",
      title: "Shell",
      terminal: { cwd: "/tmp" },
    });
    await addSurfaceApi(request, ws.id, t1.rev, t1.tabId, {
      target_stack_id: t1.stackId,
      split_dir: "h",
      split_after: true,
      surface: { kind: "webview", title: "Docs", webview: { url: "/present/@0/m.html" } },
    });

    const context = await browser.newContext({
      viewport: { width: 375, height: 812 },
      hasTouch: true,
      isMobile: true,
    });
    const page: Page = await context.newPage();
    try {
      await page.addInitScript(() => {
        localStorage.setItem("hexokit-compose-strip", "false");
      });
      await page.goto(`/workspace/${ws.slug}/${t1.tabId}`);
      const bar = page.getByTestId("grid-mobile-stack-bar");
      await expect(bar).toBeVisible();
      // Switch to Stack 1 (Shell) since addSurfaceApi focused Stack 2 (Docs)
      await page.getByTestId("grid-mobile-stack-pill-0").click();
      const term = page.getByTestId(`grid-terminal-${t1.surfaceId}`);
      await expect(term).toHaveAttribute("data-is-owner", "true");
      await expect(bar.getByRole("toolbar", { name: "Terminal keys" })).toBeVisible();

      const overflow = await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      );
      expect(overflow).toBe(true);

      // Verify coarse touch target floor (>= 36px) and single-row alignment
      const addBox = await page.getByTestId("grid-mobile-add-surface").boundingBox();
      const composeBox = await page.getByTestId("grid-mobile-compose-toggle").boundingBox();
      expect(addBox!.height).toBeGreaterThanOrEqual(36);
      expect(composeBox!.height).toBeGreaterThanOrEqual(36);
      expect(Math.abs(addBox!.y - composeBox!.y)).toBeLessThan(8);

      // Fn popup opens and closes cleanly
      await bar.getByRole("button", { name: "Function keys" }).click();
      await expect(page.getByTestId("grid-mobile-fn-menu")).toBeVisible();
      await page.getByRole("menuitem", { name: "Escape" }).click();
      await expect(page.getByTestId("grid-mobile-fn-menu")).toHaveCount(0);

      // Tapping a▏ opens and focuses ComposeStrip; terminal key toolbar yields
      await page.getByTestId("grid-mobile-compose-toggle").click();
      await expect(page.getByTestId("compose-strip-input")).toBeFocused();
      await expect(bar.getByRole("toolbar", { name: "Terminal keys" })).toHaveCount(0);
    } finally {
      await context.close();
    }
  });
});
