/**
 * Demo: Approval mode picker in SpawnAgentDialog (`bypass` | `ask` | `plan`
 * gated on `can.approval.length > 1`) and MCP Servers management in Settings →
 * Agents (`user` read-only vs tool-owned Remove, literal-secret 400 validation,
 * and `$VAR` install) on desktop (1280×800) and mobile (375×812).
 *
 * Shared setup: `/api/gig/*`, `/api/fab-config`, `/api/riff*`, `/api/servers`,
 * `/ws/state`, and `/ws/terminals` are stubbed in the browser so the recording
 * never touches live daemons or real `~/.claude.json` / `~/.codex/config.toml` /
 * `~/.config/gig/`.
 */
import { test, expect, beat } from "./_demo";
import { openPalette } from "../e2e/_ready";
import { stubFabConfig } from "../e2e/_fab-config-stub";
import { stubGig } from "../e2e/_gig-stub";
import { mockStateSocket } from "../e2e/_state-socket-mock";

const SERVER = "default";

const APPROVAL_AGENT_PRESETS = [
  { name: "claude", description: "All roles on Claude", source: "shipped", session: { cli: "claude", model: "opus", effort: "high" } },
  { name: "codex", description: "All roles on Codex", source: "shipped", session: { cli: "codex", model: "gpt-6", effort: "high" } },
  { name: "pi-gemini", description: "pi coding agent", source: "shipped", session: { cli: "pi", model: "gemini-4", effort: "high" } },
];

test.describe("approval-modes-and-mcp demo", () => {
  /**
   * Proves: a user can pick an approval mode in SpawnAgentDialog (seeing
   * `bypass|ask|plan` for Claude, `bypass|ask` for Codex, hidden for `pi`)
   * and inspect/install/remove MCP servers in Settings → Agents → MCP Servers.
   *
   * Steps:
   * 1. Stub `/api/gig/*`, `/api/fab-config`, `/api/riff*`, `/api/servers`,
   *    `/ws/state`, and `/ws/terminals`; load `/default/1`.
   * 2. Open `Agent: Spawn` from the command palette; demonstrate the Approval
   *    segmented control on `after` (or its absence on `before`); close dialog.
   * 3. Jump to Settings → Agents (via `Settings: MCP servers` on `after`, or
   *    `Settings: Agents` on `before`); demonstrate read-only `user` vs
   *    removable `hexokit` rows, literal-secret 400 error, `$VAR` install, and
   *    removal on `after`.
   */
  test("approval mode selector and MCP servers management", async ({ page }) => {
    const before = process.env.DEMO_VARIANT === "before";
    await stubGig(page);
    await stubFabConfig(page);
    await page.routeWebSocket(/\/ws\/terminals/, () => {});
    await page.route("**/api/boards", (route) => route.fulfill({ json: [] }));
    await page.route("**/api/servers", (route) =>
      route.fulfill({ json: [{ name: SERVER, sessionCount: 1 }] }),
    );
    await mockStateSocket(page, {
      sessions: JSON.stringify([
        {
          name: "dev",
          windows: [
            {
              windowId: "@1",
              index: 0,
              name: "main",
              worktreePath: "/tmp/repo",
              activity: "active",
              isActiveWindow: true,
              activityTimestamp: 0,
            },
          ],
        },
      ]),
    });
    await page.route("**/api/riff/presets*", (route) =>
      route.fulfill({
        json: {
          riff_presets: [],
          roles: ["session", "worker", "review", "fast"],
          agent_presets: APPROVAL_AGENT_PRESETS,
        },
      }),
    );

    await page.goto(`/${SERVER}/1`);
    await expect(page.getByRole("button", { name: "Rename tab main" })).toBeVisible({ timeout: 10_000 });

    const palette1 = await openPalette(page);
    await palette1.fill("Agent: Spawn");
    await page.keyboard.press("Enter");
    const spawnDialog = page.getByRole("dialog", { name: "Spawn agent in dev" });
    await expect(spawnDialog).toBeVisible({ timeout: 5_000 });
    await beat(page);

    if (before) {
      await expect(page.getByRole("radiogroup", { name: "Approval mode" })).toHaveCount(0);
      await beat(page, 1_500);
      await page.keyboard.press("Escape");

      const palette2 = await openPalette(page);
      await palette2.fill("Settings: Agents");
      await page.keyboard.press("Enter");
      await expect(page.getByRole("tab", { name: "Agents" })).toHaveAttribute("aria-selected", "true");
      await expect(page.getByTestId("agent-mcp-section")).toHaveCount(0);
      await beat(page, 1_500);
      return;
    }

    const approvalGroup = page.getByRole("radiogroup", { name: "Approval mode" });
    await expect(approvalGroup).toBeVisible();
    await approvalGroup.getByRole("radio", { name: "ask" }).click();
    await beat(page);

    await spawnDialog.getByLabel("Agent preset").selectOption("codex");
    await expect(approvalGroup.getByRole("radio", { name: "plan" })).toHaveCount(0);
    await beat(page);

    await spawnDialog.getByLabel("Agent preset").selectOption("pi-gemini");
    await expect(approvalGroup).toHaveCount(0);
    await beat(page);

    await page.keyboard.press("Escape");

    const palette2 = await openPalette(page);
    await palette2.fill("Settings: MCP servers");
    await page.keyboard.press("Enter");
    const section = page.getByTestId("agent-mcp-section");
    await expect(section).toBeVisible({ timeout: 10_000 });
    await section.scrollIntoViewIfNeeded();
    await beat(page);

    await section.getByRole("button", { name: "+ Add server" }).click();
    const form = page.getByTestId("agent-mcp-add-form");
    await form.getByLabel("MCP server name").fill("github");
    await form.getByLabel("MCP command").fill("npx -y github-mcp");
    await form.getByRole("button", { name: "+ Add env" }).click();
    await form.getByLabel("Env var name").fill("GITHUB_TOKEN");
    await form.getByLabel("Env var value").fill("sk-live-secret");
    await form.getByRole("checkbox", { name: "claude" }).check();
    await form.getByRole("button", { name: "Install" }).click();
    await expect(form.getByRole("alert")).toContainText(/literal secrets are not allowed/i);
    await beat(page, 1_500);

    await form.getByLabel("Env var value").fill("$GITHUB_TOKEN");
    await form.getByRole("button", { name: "Install" }).click();
    await expect(page.getByTestId("agent-mcp-row-hexokit-github")).toBeVisible();
    await beat(page);

    const linearRow = page.getByTestId("agent-mcp-row-hexokit-linear");
    await linearRow.getByRole("button", { name: "Remove" }).click();
    await expect(linearRow).toHaveCount(0);
    await beat(page, 1_500);
  });
});
