import { test, expect, type Page } from "@playwright/test";
import { openPalette } from "./_ready";
import { stubFabConfig } from "./_fab-config-stub";
import { stubGig } from "./_gig-stub";

/**
 * Settings dialog — Agents tab: Agent CLIs section.
 *
 * Shared setup: `/api/gig/*` and `/api/fab-config` are stubbed in the browser
 * via `_gig-stub` and `_fab-config-stub` before `page.goto("/")` so no test
 * reads or mutates `~/.config/gig/` or runs real package managers. Both
 * desktop (1280×800) and mobile (375×812) viewports are exercised via palette
 * navigation (`Settings: Agent CLIs`) and direct `?settings=agents/clis` links.
 */

function gate(): { promise: Promise<void>; resolve: () => void } {
  let resolve: () => void = () => {};
  const promise = new Promise<void>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

async function openAgentClisViaPalette(page: Page) {
  await page.goto("/");
  const palette = await openPalette(page);
  await palette.fill("Settings: Agent CLIs");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("dialog", { name: "Settings" })).toBeVisible({ timeout: 10_000 });
  await expect(page.getByRole("tab", { name: "Agents" })).toHaveAttribute("aria-selected", "true");
  await expect(page.getByTestId("agent-clis-section")).toBeVisible();
}

test.describe("Settings dialog — Agent CLIs section", () => {
  /**
   * Proves: `Settings: Agent CLIs` in the command palette deep-links to
   * `?settings=agents/clis` and renders each CLI's metadata, safe homepage
   * link, installed badge, auth readiness pill, and copyable login command.
   *
   * Steps:
   * 1. Stub gig and fab; navigate to `/` and trigger `Settings: Agent CLIs`
   *    from the command palette.
   * 2. Verify the URL updates to `agents/clis` and `agent-clis-section` is visible.
   * 3. Verify `claude` shows `Claude Code`, `v2.1.352`, its external homepage
   *    link, `Installed`, and `Ready`.
   * 4. Verify `codex` shows `Sign in` and its copyable `codex login` command,
   *    and clicking `Copy` flips to `Copied`.
   * 5. Verify `kimi` shows `Not installed` and an `Install` button.
   */
  test("palette deep-links Agent CLIs with metadata, auth pills, and copyable login hint", async ({ page }) => {
    await stubGig(page);
    await stubFabConfig(page);
    await page.context().grantPermissions(["clipboard-read", "clipboard-write"]).catch(() => {});

    await openAgentClisViaPalette(page);
    expect(new URL(page.url()).searchParams.get("settings")).toBe("agents/clis");

    const claude = page.getByTestId("agent-cli-row-claude");
    await expect(claude).toContainText("Claude Code");
    await expect(claude).toContainText("v2.1.352");
    await expect(claude.getByRole("link", { name: "Open Claude Code homepage" })).toHaveAttribute(
      "href",
      "https://docs.anthropic.com/en/docs/claude-code",
    );
    await expect(page.getByTestId("agent-cli-auth-claude")).toHaveText("Ready");

    const codex = page.getByTestId("agent-cli-row-codex");
    await expect(page.getByTestId("agent-cli-auth-codex")).toHaveText("Sign in");
    await expect(codex.getByText("codex login")).toBeVisible();
    await codex.getByRole("button", { name: "Copy" }).click();
    await expect(codex.getByRole("button", { name: "Copied" })).toBeVisible();

    const kimi = page.getByTestId("agent-cli-row-kimi");
    await expect(page.getByTestId("agent-cli-auth-kimi")).toHaveText("Not installed");
    await expect(kimi.getByRole("button", { name: "Install" })).toBeVisible();
  });

  /**
   * Proves: clicking Install, Install ACP, or Upgrade disables only that CLI
   * row while in flight, displays inline confirmation on completion, and
   * updates row state on re-fetch (while a structured package-manager failure
   * shows an inline alert without crashing).
   *
   * Steps:
   * 1. Stub gig and fab; hold `/api/gig/clis/install` with a gate and open
   *    `?settings=agents/clis`.
   * 2. Choose `npm` for `kimi` and click `Install`; verify `kimi` shows
   *    `Installing…` disabled while `claude` remains enabled.
   * 3. Release the gate; verify `kimi` reports `Installed via npm`, transitions
   *    to `Installed` + `Sign in` (`kimi login`), and `Upgrade` replaces `Install`.
   * 4. Click `Install ACP` on `claude`; verify `Installed ACP adapter via npm`
   *    and the button transitions to `Upgrade ACP`.
   * 5. Arm a structured non-zero failure on the next CLI action, click `Upgrade`
   *    on `claude`, and verify the inline alert displays the error and exit code.
   */
  test("install, ACP install, upgrade, in-flight state, and inline failure feedback", async ({ page }) => {
    const gig = await stubGig(page);
    await stubFabConfig(page);

    const installGate = gate();
    let holdFirstInstall = true;
    await page.route("**/api/gig/clis/install", async (route) => {
      if (holdFirstInstall) {
        holdFirstInstall = false;
        await installGate.promise;
      }
      await route.fallback();
    });

    await page.goto("/?settings=agents/clis");
    const kimi = page.getByTestId("agent-cli-row-kimi");
    const claude = page.getByTestId("agent-cli-row-claude");
    await expect(kimi).toBeVisible();

    await kimi.getByLabel("Install method for Kimi Code CLI").selectOption("npm");
    try {
      await kimi.getByRole("button", { name: "Install" }).click();
      await expect(kimi.getByRole("button", { name: "Installing…" })).toBeDisabled();
      await expect(claude.getByRole("button", { name: "Upgrade", exact: true })).toBeEnabled();
    } finally {
      installGate.resolve();
    }

    await expect(kimi.getByRole("status")).toHaveText("Installed via npm");
    await expect(page.getByTestId("agent-cli-auth-kimi")).toHaveText("Sign in");
    await expect(kimi.getByRole("button", { name: "Upgrade", exact: true })).toBeVisible();

    await claude.getByRole("button", { name: "Install ACP", exact: true }).click();
    await expect(claude.getByRole("status")).toHaveText("Installed ACP adapter via npm");
    await expect(claude.getByRole("button", { name: "Upgrade ACP", exact: true })).toBeVisible();

    gig.failNextCliAction({ error: "brew upgrade failed", exit_code: 1 });
    await claude.getByRole("button", { name: "Upgrade", exact: true }).click();
    await expect(claude.getByRole("alert")).toHaveText("brew upgrade failed (exit 1)");
  });

  /**
   * Proves: at phone width (375×812), the Agent CLIs section wraps cleanly
   * with zero horizontal document overflow and all actions remain usable.
   *
   * Steps:
   * 1. Set viewport to 375×812, stub gig and fab, and open `?settings=agents/clis`.
   * 2. Verify `agent-clis-section` and CLI rows are visible and `scrollWidth <= clientWidth`.
   * 3. Click `Refresh` and `Install` on `kimi` and verify completion inline.
   */
  test("mobile viewport renders Agent CLIs without horizontal overflow", async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    await stubGig(page);
    await stubFabConfig(page);

    await page.goto("/?settings=agents/clis");
    const section = page.getByTestId("agent-clis-section");
    await expect(section).toBeVisible();
    const kimi = page.getByTestId("agent-cli-row-kimi");
    await expect(kimi).toBeVisible();

    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(0);

    await section.getByRole("button", { name: "Refresh" }).click();
    await kimi.getByRole("button", { name: "Install" }).click();
    await expect(kimi.getByRole("status")).toContainText("Installed via");
  });

  /**
   * Proves: when `gig` is not installed on the host, `AgentClisSection` is not
   * rendered and the existing `gig-not-installed` guidance stays intact.
   *
   * Steps:
   * 1. Stub gig with `installed: false` and fab as installed.
   * 2. Open `?settings=agents`.
   * 3. Assert `gig-not-installed` is visible and `agent-clis-section` has count 0.
   */
  test("omits Agent CLIs section when gig is not installed", async ({ page }) => {
    await stubGig(page, { installed: false });
    await stubFabConfig(page);

    await page.goto("/?settings=agents");
    await expect(page.getByTestId("gig-not-installed")).toBeVisible();
    await expect(page.getByTestId("agent-clis-section")).toHaveCount(0);
  });
});
