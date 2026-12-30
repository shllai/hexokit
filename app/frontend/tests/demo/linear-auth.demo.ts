/**
 * Demo: Zero-config Linear Public OAuth app (`shll.ai` 1-click Copy → Paste
 * callback) in Settings → Hosts → Connections.
 *
 * Before (`main`): Settings → Hosts → Connections blocks "Connect with Linear
 * (OAuth)" until an admin manually creates a Linear OAuth app and enters a
 * Client ID (error: "Enter a Linear OAuth Client ID first").
 *
 * After (this branch): "Connect with Linear (OAuth)" works immediately with
 * zero configuration on local and remote VMs, opening Linear and focusing the
 * 2-step `https://shll.ai/oauth/linear/callback/` paste box; org-private
 * Client ID + Redirect URI overrides stay neatly collapsed under "Custom OAuth
 * app".
 *
 * Runs under `just demo linear-auth [--before main]` against the throwaway rig
 * with `mockLinearAuth` (`../e2e/_linear-auth-mock.ts`) so no real Linear
 * credentials or host settings are touched.
 */
import { expect, test, beat } from "./_demo";
import { openPalette } from "../e2e/_ready";
import {
  ACME_PLAN_ID,
  mockLinearAuth,
  PLAN_ID,
  PLAN_SERVER,
} from "../e2e/_linear-auth-mock";

const READY_TIMEOUT = 30_000;

/**
 * Proves: Settings → Hosts → Connections lets any member connect Linear via
 * OAuth immediately with zero setup using the built-in public PKCE app and
 * `https://shll.ai/oauth/linear/callback/` copy-paste flow, while keeping
 * Custom OAuth app overrides collapsed and Personal API keys secondary.
 *
 * Steps:
 * 1. Mock `/api/linear/auth/*` and multi-org `/api/plans` with `mockLinearAuth`.
 * 2. Open `/default`, launch Settings → Hosts → Connections via `Cmd+K`
 *    (`Settings: Open` → Hosts tab), and scroll the Linear accounts card into view.
 * 3. Base build (`--before`): click "Connect with Linear (OAuth)" without a
 *    Client ID to demonstrate the old blocking Client ID guidance/error wall.
 * 4. PR build: click "Connect with Linear (OAuth)" directly with zero setup,
 *    hold on the auto-focused 2-step `shll.ai` paste panel, paste the callback
 *    URL to connect `shllai`, briefly open the collapsed "Custom OAuth app"
 *    disclosure, then connect `acme` via write-only API key and showcase
 *    multi-org sidebar badges + Plan DAG header.
 */
test("Settings Linear auth card and multi-org plan badges", async ({ page }, testInfo) => {
  const mobile = testInfo.project.name.includes("mobile");
  const isBefore = process.env.DEMO_VARIANT === "before";

  await page.addInitScript((isMob: boolean) => {
    window.localStorage.setItem("hexokit-sidebar-open", isMob ? "false" : "true");
    window.localStorage.setItem("hexokit-panel-sessions-scope", "all");
  }, mobile);

  await mockLinearAuth(page, {
    initialAccounts: [],
    oauthClientIDConfigured: !isBefore,
  });

  await page.goto(`/${PLAN_SERVER}`);
  if (!mobile) {
    await expect(page.locator("nav[aria-label='Groups']")).toBeVisible({ timeout: READY_TIMEOUT });
  } else {
    await expect(page.getByRole("button", { name: "Toggle navigation" })).toBeVisible({
      timeout: READY_TIMEOUT,
    });
  }

  // Open Settings → Hosts → Connections.
  const paletteInput = await openPalette(page);
  await paletteInput.fill("Settings: Open");
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", { name: "Settings" });
  await expect(dialog).toBeVisible({ timeout: READY_TIMEOUT });
  await dialog.getByRole("tab", { name: "Hosts" }).click();
  await dialog.getByTestId("settings-mcp-endpoint").scrollIntoViewIfNeeded();
  await beat(page, 1_000);

  const linearCard = dialog.getByTestId("settings-linear-auth-card");
  await linearCard.scrollIntoViewIfNeeded();
  await beat(page, 1_200);

  // Base build (--before): clicking Connect without a manually entered Client ID fails.
  const guidance = linearCard.getByTestId("linear-oauth-client-id-guidance");
  if ((await guidance.count()) > 0) {
    await linearCard.getByTestId("linear-oauth-connect-btn").click();
    await beat(page, 2_000);
    return;
  }

  // PR build: 1. Zero-config OAuth connect -> 2-step shll.ai copy-paste -> shllai connected.
  await linearCard.getByTestId("linear-oauth-connect-btn").click();
  await expect(linearCard.getByTestId("linear-oauth-pending")).toBeVisible();
  await linearCard.getByTestId("linear-oauth-pending").scrollIntoViewIfNeeded();
  await beat(page, 1_400);

  await linearCard
    .getByTestId("linear-oauth-callback-input")
    .fill("https://shll.ai/oauth/linear/callback/?code=demo_code_1&state=st_e2e_1");
  await linearCard.getByTestId("linear-oauth-complete-btn").click();
  await expect(linearCard.getByTestId("linear-account-row-shllai")).toBeVisible();
  await beat(page, 1_200);

  // Briefly reveal the collapsed Custom OAuth app override panel, then close it.
  await linearCard.getByTestId("linear-oauth-custom-toggle").click();
  await expect(linearCard.getByTestId("linear-oauth-custom-panel")).toBeVisible();
  await linearCard.getByTestId("linear-oauth-custom-panel").scrollIntoViewIfNeeded();
  await beat(page, 1_200);
  await linearCard.getByTestId("linear-oauth-custom-toggle").click();

  // 2. Write-only Personal API key -> acme connected, input immediately cleared.
  await linearCard.getByTestId("linear-api-key-toggle").click();
  const keyInput = linearCard.getByTestId("linear-api-key-input");
  await keyInput.scrollIntoViewIfNeeded();
  await keyInput.fill("lin_api_demo_acme_secret_987654321");
  await beat(page, 700);
  await linearCard.getByTestId("linear-api-key-submit").click();
  await expect(keyInput).toHaveValue("");
  await expect(linearCard.getByTestId("linear-account-row-acme")).toBeVisible();
  await linearCard.getByTestId("linear-accounts-list").scrollIntoViewIfNeeded();
  await beat(page, 1_400);

  // 3. Close Settings and showcase multi-org sidebar badges + Plan DAG header badge.
  await dialog.getByRole("button", { name: "Close settings" }).click();
  if (mobile) {
    await page.getByRole("button", { name: "Toggle navigation" }).click();
    const drawer = page.getByRole("dialog");
    await expect(drawer.getByTestId(`sidebar-plan-org-${PLAN_ID}`)).toHaveText("shllai");
    await expect(drawer.getByTestId(`sidebar-plan-org-${ACME_PLAN_ID}`)).toHaveText("acme");
    await beat(page, 1_600);
    await drawer.getByTestId(`sidebar-plan-item-${PLAN_ID}`).getByRole("link").click();
    await expect(page).toHaveURL(new RegExp(`/plan/${PLAN_ID}$`));
    await expect(page.getByTestId("mobile-plan-org-badge")).toHaveText("shllai");
    await beat(page, 1_800);
  } else {
    const sidebar = page.locator("nav[aria-label='Groups']");
    await expect(sidebar.getByTestId(`sidebar-plan-org-${PLAN_ID}`)).toHaveText("shllai");
    await expect(sidebar.getByTestId(`sidebar-plan-org-${ACME_PLAN_ID}`)).toHaveText("acme");
    await sidebar.getByTestId(`sidebar-plan-item-${PLAN_ID}`).hover();
    await expect(page.getByTestId("plan-flyout-org-badge")).toHaveText("shllai");
    await beat(page, 1_600);
    await sidebar.getByTestId(`sidebar-plan-item-${PLAN_ID}`).getByRole("link").click();
    await expect(page).toHaveURL(new RegExp(`/plan/${PLAN_ID}$`));
    await expect(page.getByTestId("plan-org-badge")).toHaveText("shllai");
    await beat(page, 1_800);
  }
});
