/**
 * Demo: Settings → Agents → Agent CLIs — view installed CLIs and auth
 * readiness, copy a login hint, and install a missing CLI + ACP adapter with
 * one click on desktop (1280×800) and mobile (375×812).
 *
 * Shared setup: `/api/gig/*` and `/api/fab-config` are stubbed in the browser
 * via `_gig-stub` and `_fab-config-stub` so the recording never touches the
 * host's real `~/.config/gig/` or runs real package managers.
 */
import { test, expect, beat } from "./_demo";
import { openPalette } from "../e2e/_ready";
import { stubFabConfig } from "../e2e/_fab-config-stub";
import { stubGig } from "../e2e/_gig-stub";

test.describe("settings-agent-clis demo", () => {
  /**
   * Proves: a user can jump to Settings → Agents → Agent CLIs via the command
   * palette, inspect auth readiness and copy a sign-in command, and install a
   * missing CLI and ACP adapter.
   *
   * Steps:
   * 1. Install the gig and fab stubs and load `/`.
   * 2. Open the command palette and select `Settings: Agent CLIs`.
   * 3. Dwell on the Agent CLIs section showing Ready, Sign in, and Not installed.
   * 4. Copy `codex login` on Codex, then install `kimi` via `npm` and `Install ACP` on `claude`.
   */
  test("inspect auth readiness, copy login hint, and install CLI and ACP adapter", async ({ page }) => {
    await stubGig(page);
    await stubFabConfig(page);

    await page.goto("/");
    const palette = await openPalette(page);
    await palette.fill("Settings: Agent CLIs");
    await page.keyboard.press("Enter");

    const section = page.getByTestId("agent-clis-section");
    await expect(section).toBeVisible({ timeout: 10_000 });
    await beat(page);

    const codex = page.getByTestId("agent-cli-row-codex");
    await codex.scrollIntoViewIfNeeded();
    await codex.getByRole("button", { name: "Copy" }).click();
    await expect(codex.getByRole("button", { name: "Copied" })).toBeVisible();
    await beat(page);

    const kimi = page.getByTestId("agent-cli-row-kimi");
    await kimi.scrollIntoViewIfNeeded();
    await kimi.getByLabel("Install method for Kimi Code CLI").selectOption("npm");
    await kimi.getByRole("button", { name: "Install" }).click();
    await expect(kimi.getByRole("status")).toHaveText("Installed via npm");
    await beat(page);

    const claude = page.getByTestId("agent-cli-row-claude");
    await claude.scrollIntoViewIfNeeded();
    await claude.getByRole("button", { name: "Install ACP" }).click();
    await expect(claude.getByRole("status")).toHaveText("Installed ACP adapter via npm");
    await beat(page, 1_500);
  });
});
