/**
 * Demo: cumulative session stats (`14 turns · ~$0.64` in the PANE `ctx` row,
 * plus `Session`, `Session tokens`, `Est. cost`, and lazy `Quota` inside the
 * Agent details popover) and local non-secret quota indicators in Settings →
 * Agents → Agent CLIs across desktop (1280×800) and mobile (375×812).
 *
 * Shared setup: mocks `/api/servers` and `/ws/state` via `_state-socket-mock`
 * with a Codex agent pane carrying cumulative session stats, and stubs
 * `/api/gig/*` and `/api/fab-config` via `_gig-stub` and `_fab-config-stub` so
 * the recording runs without touching live user configs or provider endpoints.
 */
import { test, expect, beat } from "./_demo";
import { stubFabConfig } from "../e2e/_fab-config-stub";
import { stubGig } from "../e2e/_gig-stub";
import { mockStateSocket } from "../e2e/_state-socket-mock";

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

test.describe("session-stats-quota demo", () => {
  /**
   * Proves: a user can inspect cumulative session turns/tokens/duration/cost
   * and lazy CLI quota on an agent pane, then view local non-secret quota
   * windows inside Settings → Agents → Agent CLIs.
   *
   * Steps:
   * 1. Stub gig/fab and mock `/default/1` with a 14-turn Codex pane.
   * 2. Inspect the PANE `ctx` cumulative continuation line (`14 turns · ~$0.64`)
   *    and open the `Agent details` popover to reveal session totals and quota.
   * 3. Navigate to `/?settings=agents/clis` and dwell on Codex's `Quota` row.
   */
  test("inspect cumulative session stats and local CLI quota", async ({ page }, info) => {
    await page.addInitScript(() => {
      localStorage.setItem("hexokit-sidebar-section-pane", "true");
    });
    await stubGig(page);
    await stubFabConfig(page);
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

    await page.goto(`/${SERVER}/1`);
    if (info.project.name === "mobile") {
      const toggle = page.getByRole("button", { name: "Toggle navigation" });
      await expect(toggle).toBeVisible({ timeout: 10_000 });
      if (!(await page.getByRole("dialog").isVisible())) {
        await toggle.click();
      }
      await expect(page.getByTestId("register-context-session")).toBeVisible({ timeout: 10_000 });
      await beat(page, 1_500);
    } else {
      await expect(page.getByTestId("register-context-session")).toBeVisible({ timeout: 10_000 });
      await beat(page);

      const usagePill = page.getByTestId("tty-hdr-ctx");
      await expect(usagePill).toBeVisible({ timeout: 10_000 });
      await usagePill.click();
      await expect(page.getByTestId("agent-details-quota")).toBeVisible({ timeout: 10_000 });
      await beat(page, 1_500);
    }

    await page.goto("/?settings=agents/clis");
    const codexQuota = page.getByTestId("agent-cli-quota-codex");
    await codexQuota.scrollIntoViewIfNeeded();
    await expect(codexQuota).toBeVisible({ timeout: 10_000 });
    await beat(page, 1_500);
  });
});
