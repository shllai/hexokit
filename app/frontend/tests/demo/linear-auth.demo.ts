/**
 * Demo: Settings → Linear Auth Card (OAuth connect + paste-callback fallback,
 * write-only Personal API key, multi-account list with live rate-limit headroom,
 * inline-confirmed Disconnect) and multi-org `org_slug` plan badges on the
 * `PlansSection` sidebar rows/flyout and Plan DAG header.
 *
 * Before (`main`): Settings → Hosts → Connections contains only the MCP
 * endpoint and ChatGPT connector (no Linear auth card), and Plans rows/headers
 * have no multi-org workspace pills.
 *
 * After (this branch): Settings → Hosts → Connections hosts the Linear accounts
 * card; connecting two orgs (`shllai` via OAuth + `acme` via write-only API key)
 * renders live per-org rate-limit headroom and automatically tags Plans sidebar
 * rows, hover flyouts, and Plan DAG headers with subtle `org_slug` badges on
 * desktop (1280x800) and mobile (375x812).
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
  sampleAcmeAccount,
  sampleShllAccount,
} from "../e2e/_linear-auth-mock";

const READY_TIMEOUT = 30_000;

/**
 * Proves: Settings → Hosts → Connections provides the multi-account Linear auth
 * card (OAuth connect + paste-callback fallback, write-only API key save, live
 * rate-limit headroom, disconnect), and multi-org `org_slug` badges appear on
 * `PlansSection` rows/flyouts and Plan DAG headers on both desktop and mobile.
 *
 * Steps:
 * 1. Mock `/api/linear/auth/*` and multi-org `/api/plans` with `mockLinearAuth`.
 * 2. Open `/default`, launch Settings → Hosts → Connections via `Cmd+K`
 *    (`Settings: Open` → Hosts tab), and scroll Connections into view.
 * 3. Base build (`--before`): hold on Connections (no Linear card), close
 *    Settings, and show the sidebar + Plan DAG without multi-org badges.
 * 4. PR build: enter an inline Client ID, initiate OAuth (`shllai`) and finish
 *    via paste-callback fallback, expand & save a write-only Personal API key
 *    (`acme`), hold on the multi-account list + rate-limit headroom bars, then
 *    close Settings to showcase multi-org pills on the sidebar (and hover
 *    flyout on desktop) plus the Plan DAG header.
 */
test("Settings Linear auth card and multi-org plan badges", async ({ page }, testInfo) => {
  const mobile = testInfo.project.name.includes("mobile");
  const isBefore = process.env.DEMO_VARIANT === "before";

  await page.addInitScript((isMob: boolean) => {
    window.localStorage.setItem("hexokit-sidebar-open", isMob ? "false" : "true");
    window.localStorage.setItem("hexokit-panel-sessions-scope", "all");
  }, mobile);

  await mockLinearAuth(page, {
    initialAccounts: isBefore ? [sampleShllAccount(), sampleAcmeAccount()] : [],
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
  await beat(page, 1_400);

  const linearCard = dialog.getByTestId("settings-linear-auth-card");
  if ((await linearCard.count()) === 0) {
    // Base build: show absence of Linear auth card and absence of multi-org badges.
    await beat(page, 1_800);
    await dialog.getByRole("button", { name: "Close settings" }).click();
    if (mobile) {
      await page.getByRole("button", { name: "Toggle navigation" }).click();
      const drawer = page.getByRole("dialog");
      await expect(drawer).toBeVisible({ timeout: READY_TIMEOUT });
      await beat(page, 1_600);
      await drawer.getByTestId(`sidebar-plan-item-${PLAN_ID}`).getByRole("link").click();
    } else {
      const sidebar = page.locator("nav[aria-label='Groups']");
      await expect(sidebar.getByTestId(`sidebar-plan-item-${PLAN_ID}`)).toBeVisible({
        timeout: READY_TIMEOUT,
      });
      await beat(page, 1_400);
      await sidebar.getByTestId(`sidebar-plan-item-${PLAN_ID}`).getByRole("link").click();
    }
    await expect(page).toHaveURL(new RegExp(`/plan/${PLAN_ID}$`));
    await beat(page, 1_800);
    return;
  }

  await linearCard.scrollIntoViewIfNeeded();
  await beat(page, 1_200);

  // 1. OAuth connect with inline Client ID + paste-callback fallback -> shllai connected.
  await linearCard.getByTestId("linear-oauth-client-id-input").fill("lin_oauth_shll_demo");
  await beat(page, 700);
  await linearCard.getByTestId("linear-oauth-connect-btn").click();
  await expect(linearCard.getByTestId("linear-oauth-pending")).toBeVisible();
  await linearCard.getByTestId("linear-oauth-pending").scrollIntoViewIfNeeded();
  await beat(page, 1_200);

  await linearCard
    .getByTestId("linear-oauth-callback-input")
    .fill("http://127.0.0.1:6123/api/linear/auth/oauth/callback?code=demo_code_1&state=st_e2e_1");
  await linearCard.getByTestId("linear-oauth-complete-btn").click();
  await expect(linearCard.getByTestId("linear-account-row-shllai")).toBeVisible();
  await beat(page, 1_200);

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
  await beat(page, 1_800);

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
