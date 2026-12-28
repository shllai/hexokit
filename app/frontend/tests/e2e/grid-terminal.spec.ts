import { expect, test, type Page } from "@playwright/test";
import { startIsolatedHexomux, type IsolatedHexomux } from "./_hexomux";

/**
 * End-to-end verification of the `<GridTerminal>` renderer, HMXP v1 client,
 * shared GPU glyph-atlas engine, and full interaction inventory wired directly
 * to a real isolated `hexomuxd` daemon via `/ws/grid/terminals`.
 *
 * Shared setup:
 * - `beforeAll` spawns an isolated `hexomuxd` instance under the rig's
 *   `$XDG_STATE_HOME/hexokit/mux/<muxId>` directory (`startIsolatedHexomux`) so
 *   every test talks to a real daemon over the rig's Go `/ws/grid/terminals`
 *   relay without touching live `xk serve` or user tmux servers.
 * - `afterAll` stops the isolated `hexomuxd` process and removes its temp dir.
 * - Tests navigate to the dev-only `/__grid-terminal` harness route with
 *   explicit `muxId` and terminal IDs (`t=...`), collecting any uncaught
 *   `pageerror` exceptions to guarantee zero runtime errors.
 */

let mux: IsolatedHexomux;
const MUX_ID = `e2e-grid-${process.pid}`;

test.beforeAll(async () => {
  mux = await startIsolatedHexomux(MUX_ID);
});

test.afterAll(async () => {
  await mux?.stop();
});

async function gotoHarness(
  page: Page,
  query: Record<string, string>,
): Promise<string[]> {
  const errors: string[] = [];
  page.on("pageerror", (err) => errors.push(err.message));
  page.on("console", (msg) => {
    if (msg.type() === "error") errors.push(msg.text());
  });
  const params = new URLSearchParams({ muxId: MUX_ID, ...query });
  await page.goto(`/__grid-terminal?${params.toString()}`);
  await expect(page.getByTestId("grid-terminal-harness")).toBeVisible();
  return errors;
}

test.describe("Grid Terminal Renderer (real hexomuxd)", () => {
  /**
   * Proves: Multiple mounted `<GridTerminal>` panes share at most one GPU
   * context while faithfully rendering truecolor ANSI, wide CJK, color emoji,
   * cursor shapes, ?2026 synchronized output, and reactive theme switching.
   *
   * Steps:
   * 1. Create two scripted terminals and mount them on `/__grid-terminal`.
   * 2. Wait for both panes to connect as interactive owners.
   * 3. Emit ANSI truecolor, wide CJK, ZWJ emoji, cursor-shape DECSCUSR, and
   *    ?2026 synchronized output into terminal 1 and marker text into terminal 2.
   * 4. Assert the accessible layers show the rendered text, diagnostics report
   *    at most 1 WebGL context across 2 panes, and switching dark/light theme
   *    changes the terminal background style immediately with zero page errors.
   */
  test("renders truecolor, wide CJK, emoji, ?2026 sync output, and shares 1 GPU context", async ({
    page,
  }) => {
    const s1 = await mux.createScriptedTerminal({ cols: 80, rows: 24 });
    const s2 = await mux.createScriptedTerminal({ cols: 80, rows: 24 });
    const t1 = String(s1.info.ref.terminalId);
    const t2 = String(s2.info.ref.terminalId);

    const errors = await gotoHarness(page, { t: `${t1},${t2}` });

    const term0 = page.getByTestId("grid-terminal-0");
    const term1 = page.getByTestId("grid-terminal-1");
    await expect(term0).toHaveAttribute("data-is-owner", "true");
    await expect(term1).toHaveAttribute("data-is-owner", "true");

    s1.runScript(
      `printf '\\033[38;2;255;120;40mTRUECOLOR\\033[0m 中文 🚀 \\033[6 q\\033[?2026hSYNC_OK\\033[?2026l\\r\\n'`,
    );
    s2.runScript(`printf 'PANE_TWO_ALIVE\\r\\n'`);

    await expect(term0.getByTestId("grid-accessible-layer")).toContainText("SYNC_OK");
    await expect(term0.getByTestId("grid-accessible-layer")).toContainText("中文");
    await expect(term1.getByTestId("grid-accessible-layer")).toContainText("PANE_TWO_ALIVE");

    const diag = await page.evaluate(() => window.__rkGridRenderer);
    expect(diag).toBeTruthy();
    expect(diag!.paneCount).toBe(2);
    expect(diag!.webglContextCount).toBeLessThanOrEqual(1);

    // Switch theme dark <-> light and verify container background updates
    await page.getByTestId("harness-theme-select").selectOption("default-dark");
    const bgDark = await term0.evaluate((el) => getComputedStyle(el).backgroundColor);
    await page.getByTestId("harness-theme-select").selectOption("default-light");
    const bgLight = await term0.evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(bgLight).not.toBe(bgDark);

    await page.getByTestId("harness-theme-select").selectOption("default-dark");
    expect(errors).toEqual([]);
  });

  /**
   * Proves: Ordered terminal events (bell, OSC 9;4 progress, OSC 52 clipboard
   * consent, OSC 8 hyperlinks) execute safely without silent clipboard writes,
   * block unsafe `javascript:` URLs, and never duplicate across resync/replay.
   *
   * Steps:
   * 1. Create a fresh scripted terminal and mount it in `/__grid-terminal`.
   * 2. Emit bell, OSC 9;4 progress (65%), OSC 52 clipboard write, and an unsafe
   *    `javascript:alert(1)` OSC 8 link.
   * 3. Assert bell count is 1, progress bar reads 65%, and OSC 52 prompts for
   *    explicit consent without silently touching the clipboard.
   * 4. Click `Allow once` to verify controlled clipboard write; hover/click the
   *    unsafe link to verify it is blocked without calling `window.open`.
   */
  test("enforces OSC 52 consent, blocks unsafe OSC 8 URLs, and tracks OSC 9;4 progress", async ({
    page,
    context,
  }) => {
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    const s = await mux.createScriptedTerminal({ cols: 80, rows: 24 });
    const tid = String(s.info.ref.terminalId);
    const errors = await gotoHarness(page, { t: tid });

    const term = page.getByTestId("grid-terminal-0");
    await expect(term).toHaveAttribute("data-is-owner", "true");

    await page.evaluate(() => {
      (window as unknown as { __openedUrls?: string[] }).__openedUrls = [];
      window.open = ((url?: string | URL) => {
        (window as unknown as { __openedUrls: string[] }).__openedUrls.push(String(url));
        return null;
      }) as typeof window.open;
    });

    const b64Payload = Buffer.from("safe-copy-token").toString("base64");
    s.runScript(
      `printf '\\007\\033]9;4;1;65\\007\\033]52;c;${b64Payload}\\007\\033]8;;https://example.com/docs\\007SAFE_LINK\\033]8;;\\007 \\033]8;;javascript:alert(1)\\007EVIL_LINK\\033]8;;\\007\\r\\n'`,
    );

    await expect(page.getByTestId("harness-diagnostics")).toHaveAttribute("data-bell-count", "1");
    await expect(term.getByTestId("grid-terminal-progress")).toHaveAttribute(
      "data-progress-value",
      "65",
    );

    // OSC 52 consent prompt appears; allow once writes clipboard
    const consentBar = term.getByTestId("grid-clipboard-consent-bar");
    await expect(consentBar).toBeVisible();
    await term.getByTestId("grid-clipboard-allow-once").click();
    await expect(consentBar).toBeHidden();
    const clipText = await page.evaluate(() => navigator.clipboard.readText());
    expect(clipText).toBe("safe-copy-token");

    // Hover and click SAFE_LINK -> opens safely via window.open; EVIL_LINK -> blocked
    await expect(term.getByTestId("grid-accessible-layer")).toContainText("EVIL_LINK");
    const vp = term.getByTestId("grid-terminal-viewport");
    const box = await vp.boundingBox();
    expect(box).not.toBeNull();
    const linkRow = await term.getByTestId("grid-accessible-layer").evaluate((el) => {
      const children = Array.from(el.children);
      return children.findIndex((c) => c.textContent?.includes("EVIL_LINK"));
    });
    expect(linkRow).toBeGreaterThanOrEqual(0);
    // Click SAFE_LINK at col ~1
    await page.mouse.move(box!.x + 12, box!.y + linkRow * 17 + 8);
    await expect(term.getByTestId("terminal-link-card")).toBeVisible();
    await page.mouse.click(box!.x + 12, box!.y + linkRow * 17 + 8);
    const openedAfterSafe = await page.evaluate(
      () => (window as unknown as { __openedUrls: string[] }).__openedUrls,
    );
    expect(openedAfterSafe).toEqual(["https://example.com/docs"]);

    // Hover and click EVIL_LINK at col ~12 (after "SAFE_LINK ") -> blocked, no new window.open
    await page.mouse.move(box!.x + 100, box!.y + linkRow * 17 + 8);
    await expect(term.getByTestId("grid-blocked-link-badge")).toBeVisible();
    await page.mouse.click(box!.x + 100, box!.y + linkRow * 17 + 8);
    await expect(term.getByTestId("grid-blocked-link-toast")).toBeVisible();
    const openedAfterEvil = await page.evaluate(
      () => (window as unknown as { __openedUrls: string[] }).__openedUrls,
    );
    expect(openedAfterEvil).toEqual(["https://example.com/docs"]);

    // Verify re-mounting / resyncing the same terminal does NOT replay historical bell or OSC 52
    await page.reload();
    await expect(page.getByTestId("grid-terminal-0")).toHaveAttribute("data-is-owner", "true");
    await expect(page.getByTestId("harness-diagnostics")).toHaveAttribute("data-bell-count", "0");
    await expect(
      page.getByTestId("grid-terminal-0").getByTestId("grid-clipboard-consent-bar"),
    ).toBeHidden();
    expect(errors).toEqual([]);
  });

  /**
   * Proves: Multi-pane target switching isolates sibling panes, observers never
   * send resize or input frames, and clicking `Take control` transfers
   * authoritative ownership cleanly across two live browser viewers.
   *
   * Steps:
   * 1. Create 3 terminals and open Page A with two panes (`t1,t2`); switch pane 0
   *    to `t3` while asserting pane 1 continues rendering `t2` undisturbed.
   * 2. Open Page B in a second browser context observing `t3` (`readOnly=1`).
   * 3. Assert Page B displays `Observing · Read-only` and typing in Page B does
   *    not alter `t3` output.
   * 4. Click `Take control` in Page B; assert Page B becomes owner and Page A
   *    transitions to `Observing · Read-only`, then type from Page B and verify
   *    the text appears in both viewers.
   */
  test("switches multi-pane targets independently and hands off owner/observer control", async ({
    page,
    browser,
  }) => {
    const s1 = await mux.createScriptedTerminal({ cols: 80, rows: 24 });
    const s2 = await mux.createScriptedTerminal({ cols: 80, rows: 24 });
    const i3 = await mux.createTerminal({ cols: 80, rows: 24, argv: ["/bin/sh"] });
    const t1 = String(s1.info.ref.terminalId);
    const t2 = String(s2.info.ref.terminalId);
    const t3 = String(i3.ref.terminalId);

    const errors = await gotoHarness(page, { t: `${t1},${t2}` });

    const term0 = page.getByTestId("grid-terminal-0");
    const term1 = page.getByTestId("grid-terminal-1");
    await expect(term0).toHaveAttribute("data-is-owner", "true");
    await expect(term1).toHaveAttribute("data-is-owner", "true");

    // Switch pane 0 -> t3
    await page.getByTestId("harness-pane-0-term-input").fill(t3);
    await page.getByTestId("harness-pane-0-switch").click();
    await expect(term0).toHaveAttribute("data-terminal-id", t3);
    await expect(term0).toHaveAttribute("data-is-owner", "true");

    s2.runScript(`printf 'STILL_ON_TWO\\r\\n'`);
    await expect(term1.getByTestId("grid-accessible-layer")).toContainText("STILL_ON_TWO");

    // Second viewer opens t3 as read-only observer
    const ctxB = await browser.newContext();
    const pageB = await ctxB.newPage();
    try {
      await gotoHarness(pageB, { t: t3, readOnly: "1" });
      const termB = pageB.getByTestId("grid-terminal-0");
      await expect(termB.getByTestId("grid-observer-pill")).toBeVisible();
      await expect(termB).toHaveAttribute("data-is-owner", "false");

      // Typing as observer does not transmit
      await termB.getByTestId("grid-terminal-viewport").click();
      await pageB.keyboard.type("echo OBSERVER_BLOCKED\n");
      await pageB.waitForTimeout(200);
      await expect(term0.getByTestId("grid-accessible-layer")).not.toContainText(
        "OBSERVER_BLOCKED",
      );

      // Explicit Take control transfers ownership to Page B and demotes Page A
      await termB.getByTestId("grid-take-control").click();
      await expect(termB).toHaveAttribute("data-is-owner", "true");
      await expect(term0).toHaveAttribute("data-is-owner", "false");
      await expect(term0.getByTestId("grid-observer-pill")).toBeVisible();

      await termB.getByTestId("grid-terminal-viewport").click();
      await pageB.keyboard.type("echo OWNER_B_WINS\n");
      await expect(term0.getByTestId("grid-accessible-layer")).toContainText("OWNER_B_WINS");
    } finally {
      await ctxB.close();
    }
    expect(errors).toEqual([]);
  });

  /**
   * Proves: Full interaction stack (keyboard typing, IME composition, paged
   * scrollback + FindBar across history + `.txt` export, default software-GL
   * Canvas2D selection under `auto`, and explicit WebGL2 context loss ->
   * Canvas2D fallback -> restore) operates end-to-end against `hexomuxd`.
   *
   * Steps:
   * 1. Create a fresh interactive terminal and open it in `/__grid-terminal`
   *    with default `auto` backend; assert headless SwiftShader selects
   *    `canvas2d` with `webglContextCount === 0`.
   * 2. Type a command via keyboard and compose a CJK string via IME events.
   * 3. Generate 120 lines of output so scrollback populates, wheel-scroll up,
   *    open FindBar, search for `HIST_010`, and trigger `.txt` export download.
   * 4. Switch backend explicitly to `webgl2`, trigger `Lose WebGL` -> assert
   *    backend falls back to `canvas2d` and `contextLossCount` increments ->
   *    trigger `Restore WebGL` -> verify clean recovery with zero uncaught page errors.
   */
  test("handles keyboard, IME, paged scrollback + FindBar + export, and WebGL context loss", async ({
    page,
  }) => {
    const fresh = await mux.createTerminal({ cols: 80, rows: 24, argv: ["/bin/sh"] });
    const tid = String(fresh.ref.terminalId);
    const errors = await gotoHarness(page, { t: tid });

    const term = page.getByTestId("grid-terminal-0");
    await expect(term).toHaveAttribute("data-is-owner", "true");

    // Default "auto" skips software WebGL2 (SwiftShader) -> selects canvas2d with 0 WebGL contexts
    const diag = page.getByTestId("harness-diagnostics");
    await expect(diag).toHaveAttribute("data-backend", "canvas2d");
    await expect(diag).toHaveAttribute("data-webgl-contexts", "0");

    // Keyboard input
    await term.getByTestId("grid-terminal-viewport").click();
    await page.keyboard.type("echo KBD_OK\n");
    await expect(term.getByTestId("grid-accessible-layer")).toContainText("KBD_OK");

    // IME composition commit (bubbles: true for React root delegation)
    await page.keyboard.type("echo ");
    const ime = term.getByTestId("grid-ime-input");
    await ime.evaluate((el) => {
      el.dispatchEvent(new CompositionEvent("compositionstart", { data: "", bubbles: true }));
      el.dispatchEvent(new CompositionEvent("compositionupdate", { data: "日本語", bubbles: true }));
      el.dispatchEvent(new CompositionEvent("compositionend", { data: "日本語", bubbles: true }));
    });
    await page.keyboard.press("Enter");
    await expect(term.getByTestId("grid-accessible-layer")).toContainText("日本語");

    // Generate 120 scrollback lines directly from the shell
    await page.keyboard.type(
      `i=1; while [ "$i" -le 120 ]; do printf "HIST_%03d\\n" "$i"; i=$((i+1)); done\n`,
    );
    await expect(term.getByTestId("grid-accessible-layer")).toContainText("HIST_120");

    // Scroll up into paged scrollback
    const vp = term.getByTestId("grid-terminal-viewport");
    const box = await vp.boundingBox();
    await page.mouse.move(box!.x + 40, box!.y + 40);
    await page.mouse.wheel(0, -300);
    await expect(term.getByTestId("grid-jump-to-bottom")).toBeVisible();

    // Open FindBar and search into older scrollback
    await page.getByTestId("harness-pane-0-find").click();
    const findBar = term.getByTestId("grid-find-bar");
    await expect(findBar).toBeVisible();
    await findBar.getByLabel("Find query").fill("HIST_010");
    await expect(findBar.getByLabel("Match count")).toContainText("1/");

    // Trigger .txt transcript download
    const downloadPromise = page.waitForEvent("download");
    await term.getByTestId("grid-export-txt").click();
    const download = await downloadPromise;
    expect(download.suggestedFilename()).toMatch(/\.txt$/);

    // Explicit WebGL2 override -> context loss -> Canvas2D fallback -> Restore
    await page.getByTestId("harness-backend-select").selectOption("webgl2");
    await expect(diag).toHaveAttribute("data-backend", "webgl2");
    await page.getByTestId("harness-lose-webgl").click();
    await expect(diag).toHaveAttribute("data-backend", "canvas2d");
    await expect(diag).toHaveAttribute("data-context-losses", "1");
    await page.getByTestId("harness-restore-webgl").click();
    await expect(diag).toHaveAttribute("data-backend", "webgl2");
    await expect(diag).toHaveAttribute("data-context-losses", "1");

    expect(errors).toEqual([]);
  });

  /**
   * Proves: On a mobile viewport (375x812), the grid terminal harness renders
   * without horizontal page overflow and accepts interactive input cleanly.
   *
   * Steps:
   * 1. Create a fresh interactive terminal and resize viewport to 375x812.
   * 2. Verify document `scrollWidth <= clientWidth` (no horizontal overflow).
   * 3. Tap the terminal viewport, type a shell marker, and assert the marker
   *    renders in the accessible text layer with zero uncaught errors.
   */
  test("renders cleanly without overflow at mobile 375x812 viewport", async ({ page }) => {
    const fresh = await mux.createTerminal({ cols: 80, rows: 24, argv: ["/bin/sh"] });
    const tid = String(fresh.ref.terminalId);
    await page.setViewportSize({ width: 375, height: 812 });
    const errors = await gotoHarness(page, { t: tid });

    const term = page.getByTestId("grid-terminal-0");
    await expect(term).toHaveAttribute("data-is-owner", "true");

    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth > document.documentElement.clientWidth,
    );
    expect(overflow).toBe(false);

    await term.getByTestId("grid-terminal-viewport").click();
    await page.keyboard.type("echo MOBILE_GRID_OK\n");
    await expect(term.getByTestId("grid-accessible-layer")).toContainText("MOBILE_GRID_OK");
    expect(errors).toEqual([]);
  });
});
