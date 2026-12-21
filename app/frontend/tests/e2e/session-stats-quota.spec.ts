/**
 * Cumulative session stats (PANE panel, row flyout, Agent Details popover)
 * and local non-secret gig quota (lazy popover fetch + Settings → Agents →
 * Agent CLIs) on desktop (1280×800) and mobile (375×812).
 *
 * Shared setup: `/api/servers` and `/ws/state` are mocked via
 * `_state-socket-mock` with a Codex pane carrying cumulative `contextUsage`
 * totals (`turns`, `sessionInputTokens`, `sessionOutputTokens`,
 * `estimatedCostUSD`, `sessionDurationMs`, `costSource`); `/ws/terminals` is
 * silenced; `/api/gig/*` and `/api/fab-config` are stubbed via `_gig-stub` and
 * `_fab-config-stub` so tests never touch real user configs or live daemons.
 */
import { test, expect, type Page } from "@playwright/test";
import { stubFabConfig } from "./_fab-config-stub";
import { stubGig } from "./_gig-stub";
import { mockStateSocket } from "./_state-socket-mock";

const SERVER = "default";

const sessionsPayload = JSON.stringify([
  {
    name: "api",
    windows: [
      {
        windowId: "@1",
        index: 0,
        name: "codex-h3",
        worktreePath: "/home/user/code/hexokit",
        activity: "idle",
        isActiveWindow: true,
        activityTimestamp: 0,
        agentState: "idle",
        agentIdleDuration: "2m",
        agentProvider: "codex",
        contextUsage: {
          usedTokens: 86136,
          capacityTokens: 200000,
          percent: 43,
          tps: 68.4,
          model: "gpt-6-astra",
          effort: "high",
          observedAt: "2026-12-21T12:00:00Z",
          agentSession: "codex:11111111-2222-3333-4444-555555555555",
          turns: 14,
          sessionInputTokens: 182400,
          sessionOutputTokens: 19320,
          estimatedCostUSD: 0.64,
          sessionDurationMs: 842000,
          costSource: "family_table",
        },
        panes: [
          {
            paneId: "%1",
            paneIndex: 0,
            cwd: "/home/user/code/hexokit",
            command: "codex",
            agentProvider: "codex",
            isActive: true,
            gitBranch: "main",
          },
        ],
      },
    ],
  },
]);

async function setupMockTerminal(page: Page) {
  await page.addInitScript(() => {
    localStorage.setItem("hexokit-sidebar-section-pane", "true");
  });
  await page.routeWebSocket(/\/ws\/terminals/, () => {});
  await page.route("**/api/windows/*/select*", (route) =>
    route.fulfill({ status: 200, contentType: "application/json", body: '{"ok":true}' }),
  );
  await page.route("**/api/servers", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify([{ name: SERVER, sessionCount: 1 }]),
    }),
  );
  await mockStateSocket(page, { sessions: sessionsPayload });
}

test.describe("Cumulative session stats & local gig quota", () => {
  /**
   * Proves: on desktop, cumulative session stats appear in the PANE `ctx`
   * continuation line, the row-hover flyout card, and the `Agent details`
   * popover (keeping the compact sidebar row clean), while `GET /api/gig/quota`
   * is fetched lazily only when the popover opens.
   *
   * Steps:
   * 1. Stub gig/fab and mock `/api/servers` + `/ws/state` with a 14-turn Codex
   *    pane carrying cumulative session totals; count `/api/gig/quota` calls.
   * 2. Visit `/default/1` and verify `register-context` (`43% · 86k/200k · 68t/s`)
   *    and `register-context-session` (`14 turns · ~$0.64`) are visible while
   *    zero `/api/gig/quota` requests have fired at rest.
   * 3. Hover the sidebar window row and verify `row-flyout-ctx` and
   *    `row-flyout-ctx-session` (`14 turns · ~$0.64`) appear.
   * 4. Click `tty-hdr-ctx` to open `Agent details` and verify `Session`
   *    (`14 turns · 14m`), `Session tokens` (`182k in / 19k out`), `Est. cost`
   *    (`~$0.64`), and lazy `Quota` (`primary 12% (7d)`, `resets in`) render
   *    after a single `/api/gig/quota` fetch.
   */
  test("desktop surfaces session stats across pane details and lazily loads quota on popover open", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await stubGig(page);
    await stubFabConfig(page);
    let quotaHits = 0;
    page.on("request", (req) => {
      if (new URL(req.url()).pathname.endsWith("/api/gig/quota")) quotaHits++;
    });
    await setupMockTerminal(page);

    await page.goto(`/${SERVER}/1`);
    await expect(page.getByTestId("register-context")).toContainText("43% · 86k/200k · 68t/s");
    await expect(page.getByTestId("register-context-session")).toHaveText("14 turns · ~$0.64");
    expect(quotaHits).toBe(0);

    // Compact sidebar window row remains clean (no cumulative turns/cost text).
    const row = page.locator('[data-window-id="@1"]').first();
    await expect(row).not.toContainText("14 turns");

    await row.hover();
    await expect(page.getByTestId("row-flyout-ctx")).toContainText("43% · 86k/200k · 68t/s");
    await expect(page.getByTestId("row-flyout-ctx-session")).toHaveText("14 turns · ~$0.64");

    await page.getByTestId("tty-hdr-ctx").click();
    const details = page.getByRole("dialog", { name: "Agent details" });
    await expect(details).toBeVisible();
    await expect(page.getByTestId("agent-details-session")).toHaveText("14 turns · 14m");
    await expect(page.getByTestId("agent-details-session-tokens")).toHaveText("182k in / 19k out");
    await expect(page.getByTestId("agent-details-cost")).toHaveText("~$0.64");
    await expect(page.getByTestId("agent-details-quota")).toContainText("primary 12% (7d)");
    await expect(page.getByTestId("agent-details-quota")).toContainText("resets in");
    expect(quotaHits).toBe(1);
  });

  /**
   * Proves: Settings → Agents → Agent CLIs displays local non-secret quota
   * windows for CLIs with `available: true` and omits quota blocks for
   * unavailable CLIs on desktop, while surviving quota fetch failures.
   *
   * Steps:
   * 1. Stub gig and fab; open `/?settings=agents/clis` at 1280×800.
   * 2. Verify `agent-cli-quota-codex` shows `primary 12% (7d)`, reset label,
   *    and plan note, while `agent-cli-quota-claude` does not render.
   * 3. Abort `/api/gig/quota` on Refresh and verify CLI rows still render cleanly
   *    without an error alert.
   */
  test("Settings Agent CLIs displays available quota badges and isolates quota failures", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await stubGig(page);
    await stubFabConfig(page);

    await page.goto("/?settings=agents/clis");
    const codexQuota = page.getByTestId("agent-cli-quota-codex");
    await expect(codexQuota).toContainText("primary 12% (7d)");
    await expect(codexQuota).toContainText("resets in");
    await expect(codexQuota).toContainText("plan: self_serve_business_prolite");
    await expect(page.getByTestId("agent-cli-quota-claude")).toHaveCount(0);

    await page.route("**/api/gig/quota", (route) => route.abort());
    await page.getByTestId("agent-clis-section").getByRole("button", { name: "Refresh" }).click();
    await expect(page.getByTestId("agent-cli-row-claude")).toBeVisible();
    await expect(page.getByTestId("agent-clis-section").getByRole("alert")).toHaveCount(0);
  });

  /**
   * Proves: at phone width (375×812), cumulative session stats in the drawer
   * PANE panel and local quota badges in Settings → Agents → Agent CLIs render
   * cleanly without horizontal document overflow.
   *
   * Steps:
   * 1. Set viewport to 375×812, stub gig/fab, and mock `/default/1`.
   * 2. Open the navigation drawer and verify `register-context-session` is
   *    visible with zero horizontal overflow.
   * 3. Navigate to `/?settings=agents/clis`, verify `agent-cli-quota-codex` is
   *    visible, and confirm `scrollWidth <= clientWidth`.
   */
  test("mobile renders session stats and CLI quota without horizontal overflow", async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    await stubGig(page);
    await stubFabConfig(page);
    await setupMockTerminal(page);

    await page.goto(`/${SERVER}/1`);
    const toggle = page.getByRole("button", { name: "Toggle navigation" });
    await expect(toggle).toBeVisible();
    if (!(await page.getByRole("dialog").isVisible())) {
      await toggle.click();
    }
    await expect(page.getByTestId("register-context-session")).toHaveText("14 turns · ~$0.64");

    const termOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(termOverflow).toBeLessThanOrEqual(0);

    await page.goto("/?settings=agents/clis");
    await expect(page.getByTestId("agent-cli-quota-codex")).toContainText("primary 12% (7d)");
    const settingsOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(settingsOverflow).toBeLessThanOrEqual(0);
  });
});
