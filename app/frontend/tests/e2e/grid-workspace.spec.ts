import { expect, test, type APIRequestContext, type Page } from "@playwright/test";

/**
 * End-to-end verification of the mixed-surface Grid workspace UI (`/workspace`,
 * `/workspace/$workspace`, `/workspace/$workspace/$tab`, plus `/grid*`
 * transition redirects) wired to the live Go `gridstore` API (`/api/grid/*`),
 * real isolated `hexomuxd` daemons, and `/ws/grid/terminals` HMXP v1 streams.
 *
 * Shared setup:
 * - `beforeEach` and `afterEach` clear all existing Grid workspaces via
 *   `GET /api/grid/host` and `POST /api/grid/workspaces/{id}/delete`
 *   (`force: true`) so every test starts with a clean store and leaves no
 *   orphaned `hexomuxd` processes on the throwaway rig.
 * - Desktop tests run at the default 1280×720+ viewport; the mobile test sets
 *   a 375×812 viewport to verify drawer overlay placement, Single Active Stack
 *   rendering, and bottom Stack Switcher Pill Bar behavior.
 * - Zero backend mocks: terminals spawn real shells inside `hexomuxd` under
 *   the rig's isolated `$XDG_STATE_HOME`.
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

async function dragChipTo(
  page: Page,
  chipLocator: ReturnType<Page["getByTestId"]>,
  targetX: number,
  targetY: number,
): Promise<void> {
  const box = await chipLocator.boundingBox();
  expect(box).toBeTruthy();
  const startX = box!.x + box!.width / 2;
  const startY = box!.y + box!.height / 2;
  await page.mouse.move(startX, startY);
  await page.mouse.down();
  await page.mouse.move(startX, startY + 28, { steps: 6 });
  await page.mouse.move(targetX, targetY, { steps: 12 });
  await page.mouse.up();
}

test.describe("Grid Mixed-Surface Workspace UI (real hexomuxd)", () => {
  test.beforeEach(async ({ request }) => {
    await cleanGridWorkspaces(request);
  });

  test.afterEach(async ({ request }) => {
    await cleanGridWorkspaces(request);
  });

  /**
   * Proves: A mixed-surface workspace with 5 surfaces across 3 split stacks
   * (Terminal, Webview, VS Code, GUI) supports live shell execution, stack
   * switching, sash resizing + equalization, drag-to-split, drag-to-stack, and
   * ephemeral maximize/restore without mutating `WorkspaceDoc.rev`.
   *
   * Steps:
   * 1. Seed a workspace with 5 mixed surfaces across 3 stacks (Terminal +
   *    Webview in Stack 1, VS Code in Stack 2, GUI + Webview in Stack 3).
   * 2. Navigate to `/workspace/<slug>/<tab>` and verify live shell echo in
   *    `<GridTerminal>`.
   * 3. Switch surfaces in Stack 1 via chip click, drag a split sash and double-
   *    click it to equalize weights, then maximize Stack 1 via `⤢` and restore
   *    via `Escape` while verifying `rev` stays unchanged for maximize/restore.
   * 4. Drag a surface chip from Stack 3 onto Stack 1's center to stack-merge,
   *    then drag it back out to the stage right edge to root-split.
   */
  test("mixed 5-surface / 3-stack workspace supports echo, sash resize, drag-split, drag-stack, and maximize", async ({
    page,
    request,
  }) => {
    test.setTimeout(30_000);
    const errors: string[] = [];
    page.on("pageerror", (e) => errors.push(e.message));

    const ws = await seedWorkspace(request, "mix-ws", "Mix Workspace");
    const t1 = await seedTab(request, ws.id, ws.rev, "Mixed", {
      kind: "terminal",
      title: "Shell",
      terminal: { cwd: "/tmp" },
    });
    const s2 = await addSurfaceApi(request, ws.id, t1.rev, t1.tabId, {
      target_stack_id: t1.stackId,
      surface: { kind: "webview", title: "Docs", webview: { url: "/present/@0/docs.html" } },
    });
    const s3 = await addSurfaceApi(request, ws.id, s2.rev, t1.tabId, {
      target_stack_id: t1.stackId,
      split_dir: "h",
      split_after: true,
      surface: { kind: "vscode", title: "IDE", vscode: { folder: "/tmp" } },
    });
    // Find stack 2 ID from reconciled workspace
    const recRes = await request.get(`/api/grid/workspaces/${ws.id}`);
    const recBody = (await recRes.json()) as {
      workspace: { tabs: Record<string, { layout: { children: Array<{ id: string }> } }> };
    };
    const stk2Id = recBody.workspace.tabs[t1.tabId].layout.children[1].id;

    const s4 = await addSurfaceApi(request, ws.id, s3.rev, t1.tabId, {
      target_stack_id: stk2Id,
      split_dir: "v",
      split_after: true,
      surface: { kind: "gui", title: "Desktop", gui: { target: "host" } },
    });
    const recRes2 = await request.get(`/api/grid/workspaces/${ws.id}`);
    const recBody2 = (await recRes2.json()) as {
      workspace: {
        tabs: Record<
          string,
          { layout: { children: Array<{ id?: string; children?: Array<{ id: string }> }> } }
        >;
      };
    };
    const stk3Id = recBody2.workspace.tabs[t1.tabId].layout.children[1].children![1].id;
    const s5 = await addSurfaceApi(request, ws.id, s4.rev, t1.tabId, {
      target_stack_id: stk3Id,
      surface: { kind: "webview", title: "Docs2", webview: { url: "/present/@0/docs2.html" } },
    });

    await page.goto(`/workspace/${ws.slug}/${t1.tabId}`);
    // Stack 1 currently displays s2 (added last); switch to Shell surface chip
    await page.getByTestId(`grid-surface-chip-${t1.surfaceId}`).click();
    const term = page.getByTestId(`grid-terminal-${t1.surfaceId}`);
    await expect(term).toHaveAttribute("data-is-owner", "true");

    // Live terminal echo
    await term.click();
    await page.keyboard.type("echo GRID_MIX_LIVE_OK");
    await page.keyboard.press("Enter");
    await expect(term.getByTestId("grid-accessible-layer")).toContainText("GRID_MIX_LIVE_OK");

    // Switch to Webview chip in Stack 1 and back to Shell
    await page.getByTestId(`grid-surface-chip-${s2.surfaceId}`).click();
    await expect(page.getByTestId(`grid-webview-surface-${s2.surfaceId}`)).toBeVisible();
    await page.getByTestId(`grid-surface-chip-${t1.surfaceId}`).click();
    await expect(term).toBeVisible();

    // Sash drag + double-click equalize
    const rootSash = page.getByTestId("grid-sash-root-0");
    const sashBox = await rootSash.boundingBox();
    expect(sashBox).toBeTruthy();
    await page.mouse.move(sashBox!.x + sashBox!.width / 2, sashBox!.y + sashBox!.height / 2);
    await page.mouse.down();
    await page.mouse.move(sashBox!.x + 80, sashBox!.y + sashBox!.height / 2, { steps: 5 });
    await page.mouse.up();
    const sashResp = page.waitForResponse(
      (r) => r.url().includes("/layout") && r.request().method() === "POST",
    );
    await rootSash.dblclick();
    await sashResp;

    // Ephemeral Maximize / Escape restore keeps rev unchanged
    const revBeforeRes = await request.get(`/api/grid/workspaces/${ws.id}`);
    const revBefore = ((await revBeforeRes.json()) as { workspace: { rev: number } }).workspace.rev;
    await page.getByTestId(`grid-stack-maximize-${t1.stackId}`).click();
    await expect(page.getByTestId("grid-maximized-stage")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("grid-maximized-stage")).toHaveCount(0);
    const revAfterRes = await request.get(`/api/grid/workspaces/${ws.id}`);
    const revAfter = ((await revAfterRes.json()) as { workspace: { rev: number } }).workspace.rev;
    expect(revAfter).toBe(revBefore);

    // Drag s5 chip from stk3 into center of stk1 -> stack merge
    const stk1Box = await page.getByTestId(`grid-stack-${t1.stackId}`).boundingBox();
    expect(stk1Box).toBeTruthy();
    await dragChipTo(
      page,
      page.getByTestId(`grid-surface-chip-${s5.surfaceId}`),
      stk1Box!.x + stk1Box!.width / 2,
      stk1Box!.y + stk1Box!.height / 2,
    );
    await expect(
      page.getByTestId(`grid-stack-${t1.stackId}`).getByTestId(`grid-surface-chip-${s5.surfaceId}`),
    ).toBeVisible();

    // Drag s5 back out to stage right edge (within ROOT_EDGE_PX = 18) -> root split
    const stageBox = await page.getByTestId("grid-stage").boundingBox();
    expect(stageBox).toBeTruthy();
    await dragChipTo(
      page,
      page.getByTestId(`grid-surface-chip-${s5.surfaceId}`),
      stageBox!.x + stageBox!.width - 6,
      stageBox!.y + stageBox!.height / 2,
    );
    await expect(page.getByTestId("grid-stage").locator("[data-grid-stack-id]")).toHaveCount(4);
    expect(errors).toEqual([]);
  });

  /**
   * Proves: Moving a live Terminal surface from Tab A to Tab B via the
   * promoted Row 2 solo actions menu preserves the exact `terminal_id`,
   * `incarnation`, and live shell `$$` PID with zero PTY restart.
   *
   * Steps:
   * 1. Seed a workspace with Tab A (live solo Terminal) and Tab B (Webview).
   * 2. Echo `BEFORE_PID=$$` and set a shell variable `MARKER=alive42` in Tab A's
   *    terminal, recording `data-terminal-id` and `data-incarnation`.
   * 3. Open the promoted Row 2 `Surface actions` menu (`grid-solo-more`) and
   *    select `Tab B` under `Move to Tab`.
   * 4. Switch to Tab B, assert identical `terminal_id` and `incarnation`, and
   *    echo `$MARKER:$$` to prove the exact same shell process survived.
   */
  test("atomic cross-tab move preserves live terminal_id, incarnation, and shell PID", async ({
    page,
    request,
  }) => {
    test.setTimeout(25_000);
    const ws = await seedWorkspace(request, "move-ws", "Move WS");
    const tabA = await seedTab(request, ws.id, ws.rev, "Tab A", {
      kind: "terminal",
      title: "Mover",
      terminal: { cwd: "/tmp" },
    });
    const tabB = await seedTab(request, ws.id, tabA.rev, "Tab B", {
      kind: "webview",
      title: "Web B",
      webview: { url: "/present/@0/web-b.html" },
    });

    await page.goto(`/workspace/${ws.slug}/${tabA.tabId}`);
    const term = page.getByTestId(`grid-terminal-${tabA.surfaceId}`);
    await expect(term).toHaveAttribute("data-is-owner", "true");

    const origTermId = await page
      .getByTestId(`grid-terminal-surface-${tabA.surfaceId}`)
      .getAttribute("data-terminal-id");
    const origInc = await page
      .getByTestId(`grid-terminal-surface-${tabA.surfaceId}`)
      .getAttribute("data-incarnation");

    await term.click();
    await page.keyboard.type("MARKER=alive42; echo BEFORE_PID=$$");
    await page.keyboard.press("Enter");
    await expect(term.getByTestId("grid-accessible-layer")).toContainText(/BEFORE_PID=\d+/);
    const textBefore = await term.getByTestId("grid-accessible-layer").innerText();
    const pidMatch = textBefore.match(/BEFORE_PID=(\d+)/);
    expect(pidMatch).toBeTruthy();
    const beforePid = pidMatch![1];

    // Move solo terminal surface to Tab B via promoted Row 2 surface actions menu
    await page.getByTestId("grid-solo-more").click();
    const moreMenu = page.getByTestId("grid-solo-more-menu");
    await expect(moreMenu).toBeVisible();
    await moreMenu.getByRole("button", { name: "Tab B" }).click();

    // Navigate to Tab B and confirm terminal survived without restart
    await page.getByTestId(`grid-sidebar-tab-${tabB.tabId}`).click();
    const movedWrapper = page.getByTestId(`grid-terminal-surface-${tabA.surfaceId}`);
    await expect(movedWrapper).toHaveAttribute("data-terminal-id", origTermId!);
    await expect(movedWrapper).toHaveAttribute("data-incarnation", origInc!);

    const movedTerm = page.getByTestId(`grid-terminal-${tabA.surfaceId}`);
    await expect(movedTerm).toHaveAttribute("data-is-owner", "true");
    await movedTerm.click();
    await page.keyboard.type("echo AFTER=$MARKER:$$");
    await page.keyboard.press("Enter");
    await expect(movedTerm.getByTestId("grid-accessible-layer")).toContainText(
      `AFTER=alive42:${beforePid}`,
    );
  });

  /**
   * Proves: Smart Close detaches a live terminal into Detached Resources
   * keeping its shell alive across re-attach, while explicit Shift+Click
   * terminate removes it after confirmation and closed entries can be reopened.
   *
   * Steps:
   * 1. Seed a workspace with a live Terminal and a Webview in Tab 1.
   * 2. Set a shell marker `DETACH_OK=yes` in the Terminal, then click `×`
   *    (Smart Close) to detach it into the sidebar Detached Resources tray.
   * 3. Click `Attach` in the Detached Resources tray and verify the live shell
   *    still prints `DETACH_OK=yes`.
   * 4. Shift+Click `×` to open the Terminate confirmation dialog, confirm
   *    Terminate, and verify Recently Closed records the surface and Reopen works.
   */
  test("Smart Close detaches live terminal cleanly and Terminate + Reopen Closed work", async ({
    page,
    request,
  }) => {
    test.setTimeout(25_000);
    const ws = await seedWorkspace(request, "close-ws", "Close WS");
    const tab1 = await seedTab(request, ws.id, ws.rev, "Main", {
      kind: "terminal",
      title: "Detachable",
      terminal: { cwd: "/tmp" },
    });
    const sWeb = await addSurfaceApi(request, ws.id, tab1.rev, tab1.tabId, {
      target_stack_id: tab1.stackId,
      split_dir: "h",
      split_after: true,
      surface: { kind: "webview", title: "KeepOpen", webview: { url: "/present/@0/keep.html" } },
    });
    void sWeb;

    await page.goto(`/workspace/${ws.slug}/${tab1.tabId}`);
    const term = page.getByTestId(`grid-terminal-${tab1.surfaceId}`);
    // Click the unfocused split to focus its stack (promoting stream priority normal -> high).
    await term.click();
    await expect(term).toHaveAttribute("data-is-owner", "true");
    await page.keyboard.type("DETACH_OK=yes");
    await page.keyboard.press("Enter");
    await expect(term.getByTestId("grid-accessible-layer")).toContainText("DETACH_OK=yes");

    // Smart Close live terminal -> detaches into Detached Resources tray
    await page.getByTestId(`grid-stack-close-${tab1.stackId}`).click();
    const detachedTray = page.getByTestId("grid-detached-tray");
    await expect(detachedTray).toBeVisible();

    // Re-attach from tray -> shell variable survives
    await detachedTray.locator("[data-testid^='grid-attach-btn-']").first().click();
    const reattachedTerm = page.locator("[data-testid^='grid-terminal-sfc_']").first();
    await expect(reattachedTerm).toHaveAttribute("data-is-owner", "true");
    await reattachedTerm.click();
    await page.keyboard.type("echo CHECK=$DETACH_OK");
    await page.keyboard.press("Enter");
    await expect(reattachedTerm.getByTestId("grid-accessible-layer")).toContainText(
      "CHECK=yes",
    );

    // Explicit Shift+Click Terminate -> confirm dialog -> Recently Closed -> Reopen
    const currentStack = page.locator("[data-grid-stack-id]").first();
    const stackId = await currentStack.getAttribute("data-grid-stack-id");
    await page.getByTestId(`grid-stack-close-${stackId}`).click({ modifiers: ["Shift"] });
    await expect(page.getByTestId("grid-close-dialog")).toBeVisible();
    await page.getByTestId("grid-close-dialog-terminate").click();

    const closedTray = page.getByTestId("grid-closed-tray");
    await expect(closedTray).toBeVisible();
    await closedTray.locator("[data-testid^='grid-reopen-btn-']").first().click();
    await expect(page.locator("[data-testid^='grid-terminal-sfc_']")).toBeVisible();
  });

  /**
   * Proves: Empty workspaces and webview-only tabs start zero `hexomuxd`
   * daemons (`mux_running: false`), and an exited terminal renders an honest
   * overlay whose Respawn action increments incarnation and restores live I/O.
   *
   * Steps:
   * 1. Create an empty workspace via `/workspace` Empty Host onboarding and verify
   *    the Empty Workspace state reports `hexomuxd: stopped (lazy)`.
   * 2. Click `+ Webview` to create a webview-only tab and assert `/api/grid/host`
   *    still reports `mux_running: false`.
   * 3. Add a terminal via API that prints `BYE_TERM` and exits (`exit 0`),
   *    reload/reconcile to observe the `exited` overlay, click `Respawn Process`,
   *    and verify incarnation advances cleanly to a live terminal.
   */
  test("empty workspace, webview-only 0-PTY tab, and exited terminal respawn recovery", async ({
    page,
    request,
  }) => {
    test.setTimeout(25_000);
    await page.goto("/workspace");
    await expect(page.getByTestId("grid-empty-host")).toBeVisible();
    await page.getByTestId("grid-empty-host-name").fill("Zero Mux");
    await page.getByTestId("grid-empty-host-slug").fill("zero-mux");
    await page.getByTestId("grid-empty-host-submit").click();

    await expect(page.getByTestId("grid-empty-workspace")).toBeVisible();
    await expect(page.getByTestId("grid-mux-status-badge")).toHaveAttribute(
      "data-mux-running",
      "false",
    );

    // Create webview-only tab -> mux_running remains false
    await page.getByTestId("grid-empty-ws-new-webview").click();
    await expect(page.locator("[data-testid^='grid-webview-surface-']")).toBeVisible();
    const hostCheck = await request.get("/api/grid/host");
    const hostJson = (await hostCheck.json()) as {
      workspaces: Array<{ id: string; slug: string; mux_running: boolean; rev: number }>;
    };
    const zeroWs = hostJson.workspaces.find((w) => w.slug === "zero-mux")!;
    expect(zeroWs.mux_running).toBe(false);

    // Seed an interactive terminal tab, exit its shell naturally, then respawn
    const wsRes = await request.get(`/api/grid/workspaces/${zeroWs.id}`);
    const wsJson = (await wsRes.json()) as { workspace: { rev: number } };
    const exitedTab = await seedTab(request, zeroWs.id, wsJson.workspace.rev, "ExitedTab", {
      kind: "terminal",
      title: "Interactive",
      terminal: { cwd: "/tmp" },
    });

    await page.goto(`/workspace/zero-mux/${exitedTab.tabId}`);
    const liveTerm = page.getByTestId(`grid-terminal-${exitedTab.surfaceId}`);
    await expect(liveTerm).toHaveAttribute("data-is-owner", "true");
    await liveTerm.click();
    await page.keyboard.type("exit 0");
    await page.keyboard.press("Enter");

    await expect
      .poll(
        async () => {
          const r = await request.get(`/api/grid/workspaces/${zeroWs.id}`);
          const b = (await r.json()) as {
            surfaces?: Record<string, { terminal?: { state: string } }>;
          };
          return b.surfaces?.[exitedTab.surfaceId]?.terminal?.state;
        },
        { timeout: 6000 },
      )
      .toBe("exited");

    await page.reload();
    const overlay = page.getByTestId("grid-surface-overlay");
    await expect(overlay).toHaveAttribute("data-state", "exited");
    await page.getByTestId("grid-overlay-respawn-btn").click();

    await expect(page.getByTestId(`grid-terminal-surface-${exitedTab.surfaceId}`)).toHaveAttribute(
      "data-incarnation",
      "2",
    );
  });

  /**
   * Proves: Command Palette (`Cmd/Ctrl+K`) exposes and executes Grid actions
   * (maximize/restore, stack focus, surface cycling) alongside `Alt+*` and
   * `Escape` keyboard chords.
   *
   * Steps:
   * 1. Seed a workspace with 2 split stacks (Stack 1 with 2 surfaces, Stack 2
   *    with 1 surface) and navigate to it.
   * 2. Open Command Palette with `ControlOrMeta+k`, search `Grid: Maximize`,
   *    and press Enter to maximize Stack 1; press `Escape` to restore.
   * 3. Use `Alt+ArrowRight` to focus Stack 2, then `Alt+ArrowLeft` back to
   *    Stack 1 and `Alt+BracketRight` to cycle Stack 1's active surface.
   */
  test("Command Palette parity and keyboard navigation chords work end-to-end", async ({
    page,
    request,
  }) => {
    const ws = await seedWorkspace(request, "kbd-ws", "Kbd WS");
    const t1 = await seedTab(request, ws.id, ws.rev, "Chords", {
      kind: "webview",
      title: "Web 1",
      webview: { url: "/present/@0/web1.html" },
    });
    const s2 = await addSurfaceApi(request, ws.id, t1.rev, t1.tabId, {
      target_stack_id: t1.stackId,
      surface: { kind: "vscode", title: "Code 2", vscode: { folder: "/tmp" } },
    });
    await addSurfaceApi(request, ws.id, s2.rev, t1.tabId, {
      target_stack_id: t1.stackId,
      split_dir: "h",
      split_after: true,
      surface: { kind: "webview", title: "Web 3", webview: { url: "/present/@0/web3.html" } },
    });

    await page.goto(`/workspace/${ws.slug}/${t1.tabId}`);
    // Focus Stack 1 explicitly (the split added above focused the new Stack 2)
    await page.getByTestId(`grid-stack-${t1.stackId}`).click();
    await expect(page.getByTestId(`grid-stack-${t1.stackId}`)).toHaveAttribute(
      "data-focused",
      "true",
    );

    // Open Command Palette and execute Grid: Maximize / Restore Stack
    await page.keyboard.press("ControlOrMeta+k");
    const palette = page.getByRole("dialog");
    await expect(palette).toBeVisible();
    await palette.locator("input").fill("Grid: Maximize");
    await page.keyboard.press("Enter");
    await expect(page.getByTestId("grid-maximized-stage")).toBeVisible();

    // Restore via Escape
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("grid-maximized-stage")).toHaveCount(0);

    // Alt+ArrowRight focuses Stack 2, Alt+ArrowLeft returns to Stack 1
    await page.keyboard.press("Alt+ArrowRight");
    await expect(page.getByTestId(`grid-stack-${t1.stackId}`)).toHaveAttribute(
      "data-focused",
      "false",
    );
    await page.keyboard.press("Alt+ArrowLeft");
    await expect(page.getByTestId(`grid-stack-${t1.stackId}`)).toHaveAttribute(
      "data-focused",
      "true",
    );

    // Alt+] cycles active surface inside Stack 1 (from s2 -> t1.surfaceId)
    await expect(page.getByTestId(`grid-surface-chip-${s2.surfaceId}`)).toHaveAttribute(
      "data-active",
      "true",
    );
    await page.keyboard.press("Alt+BracketRight");
    await expect(page.getByTestId(`grid-surface-chip-${t1.surfaceId}`)).toHaveAttribute(
      "data-active",
      "true",
    );
  });

  /**
   * Proves: On mobile (`375×812`), multi-stack tabs render a Single Active
   * Stack + bottom Stack Switcher Pill Bar with zero horizontal overflow, the
   * sidebar drawer opens below the persistent TopBar, and switching stacks on
   * mobile preserves the desktop split tree intact on reload.
   *
   * Steps:
   * 1. Seed a workspace with 2 split stacks and set viewport to `375×812`.
   * 2. Navigate to `/workspace/<slug>/<tab>`, verify zero horizontal page overflow
   *    (`scrollWidth <= 375`), Single Active Stack rendering, and the bottom
   *    Stack Switcher Pill Bar.
   * 3. Toggle the sidebar drawer open via TopBar hamburger, assert TopBar stays
   *    visible, then close the drawer and tap Pill 2 in the Pill Bar.
   * 4. Resize back to desktop `1280×800` and reload — assert both split stacks
   *    are still present and intact.
   */
  test("mobile (375x812) renders drawer below TopBar, Single Active Stack + Pill Bar, and preserves desktop splits", async ({
    page,
    request,
  }) => {
    const ws = await seedWorkspace(request, "mob-ws", "Mobile WS");
    const t1 = await seedTab(request, ws.id, ws.rev, "SplitTab", {
      kind: "terminal",
      title: "M-Shell",
      terminal: { cwd: "/tmp" },
    });
    const s2 = await addSurfaceApi(request, ws.id, t1.rev, t1.tabId, {
      target_stack_id: t1.stackId,
      split_dir: "h",
      split_after: true,
      surface: { kind: "webview", title: "M-Docs", webview: { url: "/present/@0/m-docs.html" } },
    });
    void s2;

    await page.setViewportSize({ width: 375, height: 812 });
    await page.goto(`/workspace/${ws.slug}/${t1.tabId}`);

    await expect(page.getByTestId("grid-mobile-single-stack")).toBeVisible();
    await expect(page.getByTestId("grid-mobile-stack-bar")).toBeVisible();
    const scrollW = await page.evaluate(() => document.documentElement.scrollWidth);
    expect(scrollW).toBeLessThanOrEqual(375);

    // Open mobile sidebar drawer and confirm TopBar toggle stays visible above it
    const navToggle = page.getByRole("button", { name: "Toggle navigation" }).first();
    await navToggle.click();
    await expect(page.getByTestId("grid-sidebar")).toBeVisible();
    await expect(navToggle).toBeVisible();
    await navToggle.click();

    // Switch stack via Pill 2
    await page.getByTestId("grid-mobile-stack-pill-1").click();
    await expect(page.locator("[data-testid^='grid-webview-surface-']")).toBeVisible();

    // Return to desktop viewport and reload -> full 2-stack split tree intact
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.reload();
    await expect(page.getByTestId("grid-stage").locator("[data-grid-stack-id]")).toHaveCount(2);
  });

  /**
   * Proves: Grid webview surfaces block same-origin HexoKit SPA routes from
   * recursive self-embedding both on address-bar submission and when rendering
   * a stored disallowed URL.
   *
   * Steps:
   * 1. Seed a workspace with two webview surfaces: one pointing to an
   *    allowlisted `/present/@0/docs.html` path and one storing
   *    `/workspace/guard-ws`.
   * 2. Navigate to `/workspace/<slug>/<tab>` and verify the allowlisted
   *    surface mounts an `<iframe>` while the stored `/workspace/guard-ws`
   *    surface renders the `blocked` overlay with zero `<iframe>`.
   * 3. Submit `/workspace/guard-ws`, `/plan/p1`, and
   *    `/present/../workspace/ws_1` in the allowlisted webview's address bar
   *    and assert an inline validation error appears without changing the
   *    stored URL.
   */
  test("webview self-embed guard blocks same-origin SPA routes on submit and stored render", async ({
    page,
    request,
  }) => {
    const ws = await seedWorkspace(request, "guard-ws", "Guard WS");
    const tab1 = await seedTab(request, ws.id, ws.rev, "Guard", {
      kind: "webview",
      title: "Allowed",
      webview: { url: "/present/@0/docs.html" },
    });
    const blockedSfc = await addSurfaceApi(request, ws.id, tab1.rev, tab1.tabId, {
      target_stack_id: tab1.stackId,
      split_dir: "h",
      split_after: true,
      surface: { kind: "webview", title: "Blocked", webview: { url: `/workspace/${ws.slug}` } },
    });

    await page.goto(`/workspace/${ws.slug}/${tab1.tabId}`);

    const allowedPane = page.getByTestId(`grid-webview-surface-${tab1.surfaceId}`);
    await expect(allowedPane.locator("iframe")).toHaveCount(1);

    const blockedPane = page.getByTestId(`grid-webview-surface-${blockedSfc.surfaceId}`);
    await expect(blockedPane.getByTestId("grid-surface-overlay")).toHaveAttribute(
      "data-state",
      "blocked",
    );
    await expect(blockedPane.locator("iframe")).toHaveCount(0);

    const urlInput = page.getByTestId(`grid-webview-url-${tab1.surfaceId}`);
    for (const badUrl of [`/workspace/${ws.slug}`, "/plan/p1", "/present/../workspace/ws_1"]) {
      await urlInput.fill(badUrl);
      await urlInput.press("Enter");
      await expect(allowedPane).toContainText("Cannot embed HexoKit app routes");
      await expect(allowedPane.locator("iframe")).toHaveCount(1);
    }
  });

  /**
   * Proves: Legacy `/grid`, `/grid/$workspace`, and `/grid/$workspace/$tab`
   * URLs redirect cleanly to `/workspace...` (preserving surface fragments),
   * and clicking a same-origin `/workspace/...` terminal link navigates in-app
   * via TanStack Router rather than embedding inside a webview.
   *
   * Steps:
   * 1. Seed a workspace with two tabs (Tab 1 with a Terminal + Webview stack,
   *    Tab 2 with a Webview).
   * 2. Visit `/grid`, `/grid/<slug>`, and `/grid/<slug>/<tab1>#<terminalSfc>`
   *    and verify each redirects cleanly to `/workspace...` and selects the
   *    addressed surface fragment.
   * 3. Dispatch a same-origin `/workspace/<slug>/<tab2>` internal terminal link
   *    event (`rk:terminal-link`) and assert the browser navigates in-app to
   *    `/workspace/<slug>/<tab2>` without opening a popup or embedding an app
   *    route in an iframe.
   */
  test("legacy /grid* routes redirect to /workspace* and same-origin /workspace terminal links navigate in-app", async ({
    page,
    request,
  }) => {
    const ws = await seedWorkspace(request, "redir-ws", "Redirect WS");
    const tab1 = await seedTab(request, ws.id, ws.rev, "Tab One", {
      kind: "terminal",
      title: "Shell",
      terminal: { cwd: "/tmp" },
    });
    const webSfc = await addSurfaceApi(request, ws.id, tab1.rev, tab1.tabId, {
      target_stack_id: tab1.stackId,
      surface: { kind: "webview", title: "Docs", webview: { url: "/present/@0/docs.html" } },
    });
    const tab2 = await seedTab(request, ws.id, webSfc.rev, "Tab Two", {
      kind: "webview",
      title: "Target Web",
      webview: { url: "/present/@0/target.html" },
    });

    // 1. /grid -> /workspace
    await page.goto("/grid");
    await expect(page).toHaveURL(/\/workspace(\/redir-ws(\/tab_[^/?#]+)?)?$/);

    // 2. /grid/<slug> -> /workspace/<slug> (auto-selecting tab)
    await page.goto(`/grid/${ws.slug}`);
    await expect(page).toHaveURL(new RegExp(`/workspace/${ws.slug}(/tab_[^/?#]+)?$`));

    // 3. /grid/<slug>/<tab1>#<surfaceId> -> /workspace/<slug>/<tab1> selecting target surface
    await page.goto(`/grid/${ws.slug}/${tab1.tabId}#${tab1.surfaceId}`);
    await expect(page).toHaveURL(new RegExp(`/workspace/${ws.slug}/${tab1.tabId}$`));
    await expect(page.getByTestId(`grid-surface-chip-${tab1.surfaceId}`)).toHaveAttribute(
      "data-active",
      "true",
    );

    // 4. Same-origin /workspace/<slug>/<tab2> terminal link navigates in-app via TanStack Router
    let popupOpened = false;
    page.on("popup", () => {
      popupOpened = true;
    });
    await page.evaluate(
      ({ slug, targetTabId }) => {
        const uri = `${window.location.origin}/workspace/${slug}/${targetTabId}`;
        document.dispatchEvent(
          new CustomEvent("rk:terminal-link", {
            detail: { kind: "url", uri, mode: "internal", server: "", windowId: "" },
            bubbles: true,
            cancelable: true,
          }),
        );
      },
      { slug: ws.slug, targetTabId: tab2.tabId },
    );
    await expect(page).toHaveURL(new RegExp(`/workspace/${ws.slug}/${tab2.tabId}$`));
    await expect(page.getByTestId(`grid-webview-surface-${tab2.surfaceId}`)).toBeVisible();
    expect(popupOpened).toBe(false);
  });
});
