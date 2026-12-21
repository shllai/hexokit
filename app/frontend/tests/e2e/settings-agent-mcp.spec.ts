import { test, expect, type Page } from "@playwright/test";
import { openPalette } from "./_ready";
import { stubFabConfig } from "./_fab-config-stub";
import { stubGig } from "./_gig-stub";

/**
 * Settings dialog — Agents tab: MCP Servers section.
 *
 * Shared setup: `/api/gig/*` and `/api/fab-config` are stubbed in the browser
 * via `_gig-stub` and `_fab-config-stub` before `page.goto` so no test reads or
 * mutates real `~/.claude.json`, `~/.codex/config.toml`, or `~/.config/gig/`.
 * Covers both desktop (1280×800) and mobile (375×812) viewports, palette
 * deep-linking (`Settings: MCP servers` → `?settings=agents/mcp`), aggregated
 * server display with read-only `user` vs removable tool-owned entries,
 * literal-secret 400 validation errors, `$VAR` installs, and removals.
 */

async function openMcpViaPalette(page: Page) {
  await page.goto("/");
  const palette = await openPalette(page);
  await palette.fill("Settings: MCP servers");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("dialog", { name: "Settings" })).toBeVisible({ timeout: 10_000 });
  await expect(page.getByRole("tab", { name: "Agents" })).toHaveAttribute("aria-selected", "true");
  await expect(page.getByTestId("agent-mcp-section")).toBeVisible();
}

test.describe("Settings dialog — MCP Servers section", () => {
  /**
   * Proves: `Settings: MCP servers` in the command palette deep-links to
   * `?settings=agents/mcp`, aggregates configured servers across CLIs, keeps
   * `user`-authored servers read-only without a Remove button, and renders
   * per-CLI status pills (`current` / `stale`) for tool-owned entries.
   *
   * Steps:
   * 1. Stub gig and fab; navigate to `/` and trigger `Settings: MCP servers`
   *    via the command palette.
   * 2. Verify the URL updates to `agents/mcp` and `agent-mcp-section` is visible.
   * 3. Verify `personal` displays a `user` badge, URL, header key chip, and
   *    no `Remove` button.
   * 4. Verify `linear` displays a `hexokit` badge, command summary, `env: LINEAR_API_KEY`
   *    chip, `claude · current` and `codex · stale` pills, and a `Remove` button.
   */
  test("palette deep-links MCP Servers and distinguishes read-only user vs tool-owned rows", async ({ page }) => {
    await stubGig(page);
    await stubFabConfig(page);

    await openMcpViaPalette(page);
    expect(new URL(page.url()).searchParams.get("settings")).toBe("agents/mcp");

    const userRow = page.getByTestId("agent-mcp-row-user-personal");
    await expect(userRow).toBeVisible();
    await expect(page.getByTestId("agent-mcp-owner-user-personal")).toHaveText("user");
    await expect(userRow).toContainText("https://user.example.com/mcp");
    await expect(userRow).toContainText("header: Authorization");
    await expect(userRow.getByRole("button", { name: "Remove" })).toHaveCount(0);

    const hexRow = page.getByTestId("agent-mcp-row-hexokit-linear");
    await expect(hexRow).toBeVisible();
    await expect(page.getByTestId("agent-mcp-owner-hexokit-linear")).toHaveText("hexokit");
    await expect(hexRow).toContainText("npx -y linear-mcp");
    await expect(hexRow).toContainText("env: LINEAR_API_KEY");
    await expect(hexRow).toContainText("claude · current");
    await expect(hexRow).toContainText("codex · stale");
    await expect(hexRow.getByRole("button", { name: "Remove" })).toBeVisible();
  });

  /**
   * Proves: submitting the Add server form with a raw literal secret surfaces
   * the backend's HTTP 400 validation error inline, while fixing it to a `$VAR`
   * reference installs the server across targeted CLIs and refreshes the list;
   * clicking Remove deletes tool-owned entries while leaving `user` entries untouched.
   *
   * Steps:
   * 1. Stub gig and fab; open `/?settings=agents/mcp`.
   * 2. Open `+ Add server`, enter name `github`, command `npx -y github-mcp`,
   *    add env `GITHUB_TOKEN=sk-live-secret`, target `claude`, and click Install.
   * 3. Verify the inline alert displays the literal-secret rejection error.
   * 4. Replace the env value with `$GITHUB_TOKEN` and click Install; verify
   *    the new `hexokit`-owned `github` row renders with `claude · current`.
   * 5. Click `Remove` on `linear`; verify `linear` disappears while `personal`
   *    remains visible.
   */
  test("validates literal secrets inline (400), installs $VAR server, and removes tool-owned server", async ({ page }) => {
    await stubGig(page);
    await stubFabConfig(page);

    await page.goto("/?settings=agents/mcp");
    const section = page.getByTestId("agent-mcp-section");
    await expect(section).toBeVisible();

    await section.getByRole("button", { name: "+ Add server" }).click();
    const form = page.getByTestId("agent-mcp-add-form");
    await expect(form).toBeVisible();

    await form.getByLabel("MCP server name").fill("github");
    await form.getByLabel("MCP command").fill("npx -y github-mcp");
    await form.getByRole("button", { name: "+ Add env" }).click();
    await form.getByLabel("Env var name").fill("GITHUB_TOKEN");
    await form.getByLabel("Env var value").fill("sk-live-secret");
    await form.getByRole("checkbox", { name: "claude" }).check();
    await form.getByRole("button", { name: "Install" }).click();

    await expect(form.getByRole("alert")).toContainText(/literal secrets are not allowed/i);

    await form.getByLabel("Env var value").fill("$GITHUB_TOKEN");
    await form.getByRole("button", { name: "Install" }).click();

    await expect(form).toHaveCount(0);
    const githubRow = page.getByTestId("agent-mcp-row-hexokit-github");
    await expect(githubRow).toBeVisible();
    await expect(githubRow).toContainText("env: GITHUB_TOKEN");
    await expect(githubRow).toContainText("claude · current");

    const linearRow = page.getByTestId("agent-mcp-row-hexokit-linear");
    await linearRow.getByRole("button", { name: "Remove" }).click();
    await expect(linearRow).toHaveCount(0);
    await expect(page.getByTestId("agent-mcp-row-user-personal")).toBeVisible();
  });

  /**
   * Proves: at phone width (375×812), the MCP Servers section and Add server
   * form stack cleanly without horizontal document overflow and remain interactive.
   *
   * Steps:
   * 1. Set viewport to 375×812, stub gig and fab, and open `/?settings=agents/mcp`.
   * 2. Verify `agent-mcp-section` is visible and `scrollWidth <= clientWidth`.
   * 3. Open `+ Add server`, switch transport to `URL`, verify no horizontal overflow,
   *    install `https://mcp.example.com/sse` as `remote`, and verify it renders.
   */
  test("mobile viewport renders MCP Servers and URL install without horizontal overflow", async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    await stubGig(page);
    await stubFabConfig(page);

    await page.goto("/?settings=agents/mcp");
    const section = page.getByTestId("agent-mcp-section");
    await expect(section).toBeVisible();

    const overflowBefore = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(overflowBefore).toBeLessThanOrEqual(0);

    await section.getByRole("button", { name: "+ Add server" }).click();
    const form = page.getByTestId("agent-mcp-add-form");
    await form.getByRole("radio", { name: "URL" }).click();
    await form.getByLabel("MCP server name").fill("remote");
    await form.getByLabel("MCP server URL").fill("https://mcp.example.com/sse");

    const overflowForm = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(overflowForm).toBeLessThanOrEqual(0);

    await form.getByRole("button", { name: "Install" }).click();
    await expect(page.getByTestId("agent-mcp-row-hexokit-remote")).toBeVisible();
  });

  /**
   * Proves: when `gig` is not installed on the host, `AgentMcpSection` is not
   * rendered and the existing `gig-not-installed` message remains intact.
   *
   * Steps:
   * 1. Stub gig with `installed: false` and fab as installed.
   * 2. Open `/?settings=agents`.
   * 3. Assert `gig-not-installed` is visible and `agent-mcp-section` has count 0.
   */
  test("omits MCP Servers section when gig is not installed", async ({ page }) => {
    await stubGig(page, { installed: false });
    await stubFabConfig(page);

    await page.goto("/?settings=agents");
    await expect(page.getByTestId("gig-not-installed")).toBeVisible();
    await expect(page.getByTestId("agent-mcp-section")).toHaveCount(0);
  });
});
