/**
 * Settings → Linear Auth Card & Multi-Org Plan Badges E2E suite.
 *
 * Shared setup: each test uses `mockLinearAuth` (`./_linear-auth-mock.ts`),
 * which intercepts `/api/linear/auth/*`, `/api/plans*`, and `linear.oauth_client_id`
 * writes to `/api/settings` on top of `mockPlanDag`, and stubs `window.open`
 * so no real Linear credentials, external browser tabs, or host settings files
 * are touched. Viewports explicitly exercise desktop (1280x800) and mobile
 * (375x812) layouts.
 */
import { test, expect } from "@playwright/test";
import { openPalette } from "./_ready";
import {
  ACME_PLAN_ID,
  mockLinearAuth,
  PLAN_ID,
  PLAN_SERVER,
  sampleAcmeAccount,
  sampleEnvAccount,
  sampleShllAccount,
} from "./_linear-auth-mock";

const READY_TIMEOUT = 15_000;

test.describe("Linear Auth & Multi-Org Badges — Desktop (1280x800)", () => {
  test.use({ viewport: { width: 1280, height: 800 } });

  /**
   * Proves: The Linear auth card is reachable via the `Cmd+K` Command Palette
   * (`Settings: Linear`), starts OAuth immediately with zero setup using the
   * built-in public PKCE app (`https://shll.ai/oauth/linear/callback/`),
   * supports cancel + error + paste-callback completion + same-org popup
   * reconnect + collapsed Custom OAuth app overrides, redacts failed/saved
   * write-only Personal API keys (clearing immediately and never persisting in
   * storage), renders env-managed accounts read-only, shows per-org rate-limit
   * headroom, and requires inline confirmation before disconnecting one org.
   *
   * Steps:
   * 1. Open `/default` with an env-managed read-only account and launch
   *    Settings → Linear through `Cmd+K` (`Settings: Linear`).
   * 2. Verify Custom OAuth app overrides are collapsed by default and env
   *    account is read-only; start OAuth directly, cancel, restart, test OAuth
   *    error, and complete via pasted `shll.ai` callback URL (`shllai` connected).
   * 3. Expand Custom OAuth app, save a custom Client ID and Redirect URI,
   *    verify the Custom app badge appears, then clear both fields back to
   *    null and verify the badge disappears (reset to built-in HexoKit app).
   * 4. Trigger a same-org OAuth reconnect via same-origin `hexokit:linear-oauth`
   *    popup `postMessage` and verify the "Reconnected shll.ai via OAuth" notice.
   * 5. Expand "Add Personal API Key", submit an unauthorized key to verify
   *    auth failure + secret redaction, then submit a valid key (`acme`) and
   *    verify the password input clears immediately and the secret never
   *    appears in page text or web storage.
   * 6. Click Disconnect on `acme`, verify Cancel aborts cleanly, then confirm
   *    Disconnect and verify only `acme` is removed while `shllai` and `env`
   *    remain intact.
   */
  test("OAuth start/cancel/error/paste/reconnect, write-only API key redaction, env read-only, rate-limit headroom, and inline disconnect", async ({
    page,
  }) => {
    test.setTimeout(30_000);
    await page.addInitScript(() => {
      window.localStorage.setItem("hexokit-sidebar-open", "true");
    });
    const stub = await mockLinearAuth(page, { initialAccounts: [sampleEnvAccount()] });

    await page.goto(`/${PLAN_SERVER}`);
    const sidebar = page.locator("nav[aria-label='Groups']");
    await expect(sidebar).toBeVisible({ timeout: READY_TIMEOUT });

    // 1. Open Settings → Linear via Cmd+K Command Palette.
    const paletteInput = await openPalette(page);
    await paletteInput.fill("Settings: Linear");
    await page.keyboard.press("Enter");

    const dialog = page.getByRole("dialog", { name: "Settings" });
    await expect(dialog).toBeVisible({ timeout: READY_TIMEOUT });
    const card = dialog.getByTestId("settings-linear-auth-card");
    await expect(card).toBeVisible();

    // Env-managed account is shown read-only with no disconnect button.
    const envRow = card.getByTestId("linear-account-row-env");
    await expect(envRow.getByTestId("linear-account-auth-badge-env")).toHaveText("env");
    await expect(envRow.getByTestId("linear-account-readonly-env")).toHaveText("LINEAR_API_KEY");
    await expect(envRow.getByTestId("linear-account-disconnect-env")).toHaveCount(0);

    // 2. Zero-config OAuth start -> cancel -> restart -> error -> complete via shll.ai URL.
    await expect(card.getByTestId("linear-oauth-custom-panel")).toHaveCount(0);
    await card.getByTestId("linear-oauth-connect-btn").click();

    await expect(card.getByTestId("linear-oauth-pending")).toBeVisible();
    expect(stub.oauthStartCalls).toHaveLength(1);
    expect(stub.oauthStartCalls[0]).toEqual({});

    // Cancellation dismisses pending panel cleanly.
    await card.getByTestId("linear-oauth-cancel-btn").click();
    await expect(card.getByTestId("linear-oauth-pending")).toBeHidden();

    // Restart and test OAuth failure before completing successfully.
    await card.getByTestId("linear-oauth-connect-btn").click();
    await expect(card.getByTestId("linear-oauth-pending")).toBeVisible();
    await card
      .getByTestId("linear-oauth-callback-input")
      .fill("https://shll.ai/oauth/linear/callback/?error=access_denied&state=st_e2e_2");
    await card.getByTestId("linear-oauth-complete-btn").click();
    await expect(card.getByRole("alert")).toContainText("access_denied");

    // Complete OAuth via pasted shll.ai callback URL.
    await card
      .getByTestId("linear-oauth-callback-input")
      .fill("https://shll.ai/oauth/linear/callback/?code=auth_code_1&state=st_e2e_2");
    await card.getByTestId("linear-oauth-complete-btn").click();

    await expect(card.getByTestId("linear-oauth-pending")).toBeHidden();
    const shllRow = card.getByTestId("linear-account-row-shllai");
    await expect(shllRow).toBeVisible();
    await expect(shllRow.getByTestId("linear-account-auth-badge-shllai")).toHaveText("OAuth");
    await expect(shllRow.getByTestId("linear-account-viewer-shllai")).toHaveText("dev@shll.ai");
    await expect(shllRow.getByTestId("linear-account-expiry-shllai")).toContainText("Expires in");
    await expect(shllRow.getByTestId("linear-account-ratelimit-shllai")).toContainText("1,380 / 1,500");
    await expect(shllRow.getByTestId("linear-account-ratelimit-reset-shllai")).toContainText("Resets in");

    // 3. Collapsed Custom OAuth app override saves Client ID + Redirect URI, then clears back to built-in defaults.
    await card.getByTestId("linear-oauth-custom-toggle").click();
    await expect(card.getByTestId("linear-oauth-custom-panel")).toBeVisible();
    await card.getByTestId("linear-oauth-client-id-input").fill("lin_oauth_client_demo");
    await card.getByTestId("linear-oauth-redirect-uri-input").fill("https://auth.corp.example/linear/cb");
    await card.getByTestId("linear-oauth-custom-save").click();
    await expect(card.getByTestId("linear-oauth-custom-panel")).toHaveCount(0);
    await expect(card.getByTestId("linear-custom-oauth-badge")).toHaveText("Custom app");

    await card.getByTestId("linear-oauth-custom-toggle").click();
    await expect(card.getByTestId("linear-oauth-custom-panel")).toBeVisible();
    await card.getByTestId("linear-oauth-client-id-input").fill("");
    await card.getByTestId("linear-oauth-redirect-uri-input").fill("");
    await card.getByTestId("linear-oauth-custom-save").click();
    await expect(card.getByTestId("linear-oauth-custom-panel")).toHaveCount(0);
    await expect(card.getByTestId("linear-custom-oauth-badge")).toHaveCount(0);
    await expect(card.getByTestId("linear-auth-notice")).toContainText("Reset Linear OAuth to built-in HexoKit app.");

    // 4. Same-org reconnect via popup postMessage clearly reports Reconnected.
    await card.getByTestId("linear-oauth-connect-btn").click();
    await expect(card.getByTestId("linear-oauth-pending")).toBeVisible();
    await page.evaluate(() => {
      window.postMessage(
        { type: "hexokit:linear-oauth", ok: true, org_slug: "shllai", org_name: "shll.ai" },
        window.location.origin,
      );
    });
    await expect(card.getByTestId("linear-oauth-pending")).toBeHidden();
    await expect(card.getByTestId("linear-auth-notice")).toContainText("Reconnected shll.ai via OAuth");

    // 5. Secondary collapsible write-only Personal API key: auth failure + redaction, then valid save.
    const badSecret = "lin_api_unauthorized_secret_999999";
    const secret = "lin_api_e2e_secret_0123456789abcdef";
    await card.getByTestId("linear-api-key-toggle").click();
    const keyInput = card.getByTestId("linear-api-key-input");
    await expect(keyInput).toHaveAttribute("type", "password");

    await keyInput.fill(badSecret);
    await card.getByTestId("linear-api-key-submit").click();
    await expect(card.getByRole("alert")).toContainText("HTTP 401");
    expect(await card.innerText()).not.toContain(badSecret);

    await keyInput.fill(secret);
    await card.getByTestId("linear-api-key-submit").click();

    await expect(keyInput).toHaveValue("");
    const acmeRow = card.getByTestId("linear-account-row-acme");
    await expect(acmeRow).toBeVisible();
    await expect(acmeRow.getByTestId("linear-account-auth-badge-acme")).toHaveText("API key");
    await expect(acmeRow.getByTestId("linear-account-ratelimit-acme")).toContainText("240 / 1,500");
    await expect(card.getByTestId("linear-auth-count")).toHaveText("3 connected");
    expect(await card.innerText()).not.toContain(secret);
    const leakedToStorage = await page.evaluate((s) => {
      return (
        JSON.stringify(window.localStorage).includes(s) ||
        JSON.stringify(window.sessionStorage).includes(s)
      );
    }, secret);
    expect(leakedToStorage).toBe(false);

    // 6. Disconnect with inline confirm (Cancel then Confirm).
    await acmeRow.getByTestId("linear-account-disconnect-acme").click();
    await expect(acmeRow.getByTestId("linear-account-confirm-box-acme")).toBeVisible();
    await acmeRow.getByTestId("linear-account-cancel-disconnect-acme").click();
    await expect(acmeRow.getByTestId("linear-account-confirm-box-acme")).toBeHidden();
    expect(stub.removeCalls).toHaveLength(0);

    await acmeRow.getByTestId("linear-account-disconnect-acme").click();
    await acmeRow.getByTestId("linear-account-confirm-disconnect-acme").click();
    await expect(acmeRow).toBeHidden();
    await expect(shllRow).toBeVisible();
    await expect(envRow).toBeVisible();
    await expect(card.getByTestId("linear-auth-count")).toHaveText("2 connected");
    expect(stub.removeCalls).toEqual([{ org_slug: "acme" }]);
  });

  /**
   * Proves: When >1 Linear account is connected, subtle `org_slug` pills appear
   * on desktop `PlansSection` sidebar rows, row hover flyouts, and Plan DAG
   * headers; reads and policy mutations stay scoped to each org's plan; and
   * disconnecting the second org removes its plan and returns immediately to
   * single-org compatibility (no org badges) without disrupting the remaining org.
   *
   * Steps:
   * 1. Open `/default` with two connected accounts (`shllai` + `acme`).
   * 2. Verify `sidebar-plan-org-<slug>` pills render for both `shllai` and
   *    `acme`, and hovering a row shows `plan-flyout-org-badge`.
   * 3. Navigate into the `acme` plan, verify `plan-org-badge` displays `acme`,
   *    and mutate `merge_mode` -> verify mutation targets `acme`.
   * 4. Navigate into the `shllai` plan, verify `plan-org-badge` displays
   *    `shllai`, and mutate `merge_mode` -> verify mutation targets `shllai`.
   * 5. Open `?settings=connections` (the backend OAuth redirect alias),
   *    disconnect `acme`, close Settings, and verify `acme`'s plan disappears
   *    from the sidebar and the remaining `shllai` plan header & sidebar hide
   *    org pills (single-org compatibility).
   */
  test("multi-org badges, org-scoped plan reads/mutations, and single-org fallback after disconnect", async ({
    page,
  }) => {
    test.setTimeout(30_000);
    await page.addInitScript(() => {
      window.localStorage.setItem("hexokit-sidebar-open", "true");
    });
    const stub = await mockLinearAuth(page, {
      initialAccounts: [sampleShllAccount(), sampleAcmeAccount()],
      oauthClientIDConfigured: true,
    });

    await page.goto(`/${PLAN_SERVER}`);
    const sidebar = page.locator("nav[aria-label='Groups']");
    await expect(sidebar.getByTestId(`sidebar-plan-item-${PLAN_ID}`)).toBeVisible({
      timeout: READY_TIMEOUT,
    });

    // Multi-org pills on both sidebar rows.
    await expect(sidebar.getByTestId(`sidebar-plan-org-${PLAN_ID}`)).toHaveText("shllai");
    await expect(sidebar.getByTestId(`sidebar-plan-org-${ACME_PLAN_ID}`)).toHaveText("acme");

    // Hover flyout shows org pill.
    await sidebar.getByTestId(`sidebar-plan-item-${PLAN_ID}`).hover();
    await expect(page.getByTestId("plan-flyout-org-badge")).toHaveText("shllai");

    // Open Acme plan -> verify badge & org-scoped mutation.
    await sidebar.getByTestId(`sidebar-plan-item-${ACME_PLAN_ID}`).getByRole("link").click();
    await expect(page).toHaveURL(new RegExp(`/plan/${ACME_PLAN_ID}$`));
    await expect(page.getByTestId("plan-org-badge")).toHaveText("acme");
    await page.getByLabel("merge_mode policy selector").selectOption("cherry-pick-ladder");
    await expect.poll(() => stub.policyMutationsByOrg).toContainEqual({
      org_slug: "acme",
      slug_id: ACME_PLAN_ID,
      merge_mode: "cherry-pick-ladder",
    });

    // Open Shllai plan -> verify badge & org-scoped mutation.
    await sidebar.getByTestId(`sidebar-plan-item-${PLAN_ID}`).getByRole("link").click();
    await expect(page).toHaveURL(new RegExp(`/plan/${PLAN_ID}$`));
    await expect(page.getByTestId("plan-org-badge")).toHaveText("shllai");
    await page.getByLabel("merge_mode policy selector").selectOption("stacked-prs");
    await expect.poll(() => stub.policyMutationsByOrg).toContainEqual({
      org_slug: "shllai",
      slug_id: PLAN_ID,
      merge_mode: "stacked-prs",
    });

    // Deep-link alias ?settings=connections lands directly on the Linear Auth Card.
    await page.goto(`/plan/${PLAN_ID}?settings=connections`);
    const dialog = page.getByRole("dialog", { name: "Settings" });
    await expect(dialog.getByTestId("settings-linear-auth-card")).toBeVisible({
      timeout: READY_TIMEOUT,
    });

    // Disconnect second account -> drops back to 1 account -> acme plan and org badges disappear.
    await dialog.getByTestId("linear-account-disconnect-acme").click();
    await dialog.getByTestId("linear-account-confirm-disconnect-acme").click();
    await expect(dialog.getByTestId("linear-auth-count")).toHaveText("1 connected");

    await dialog.getByRole("button", { name: "Close settings" }).click();
    await expect(page.getByTestId("plan-org-badge")).toBeHidden();
    await expect(sidebar.getByTestId(`sidebar-plan-item-${ACME_PLAN_ID}`)).toBeHidden();
    await expect(sidebar.getByTestId(`sidebar-plan-item-${PLAN_ID}`)).toBeVisible();
    await expect(sidebar.getByTestId(`sidebar-plan-org-${PLAN_ID}`)).toBeHidden();
  });
});

test.describe("Linear Auth & Multi-Org Badges — Mobile (375x812)", () => {
  test.use({ viewport: { width: 375, height: 812 } });

  /**
   * Proves: On a 375x812 mobile viewport, the Settings → Linear Auth Card
   * supports multi-account viewing, write-only API key addition, and disconnect
   * without horizontal overflow, and both the mobile navigation drawer's
   * `PlansSection` and the mobile Plan DAG header render `org_slug` pills when
   * >1 Linear account is connected.
   *
   * Steps:
   * 1. Open `/default?settings=hosts/linear` at 375x812 with one connected
   *    account (`shllai`), verify no horizontal overflow, and add a second
   *    account (`acme`) via the collapsible write-only API key form.
   * 2. Close Settings, open the mobile navigation drawer, and verify both
   *    `sidebar-plan-org-<slug>` pills render cleanly inside the 375px drawer.
   * 3. Tap the `HexoKit Cutover` plan to open `/plan/573761b6c268` and verify
   *    `mobile-plan-org-badge` displays `shllai` with no horizontal overflow.
   */
  test("mobile Settings Linear card, drawer multi-org badges, and mobile Plan header badge without overflow", async ({
    page,
  }) => {
    test.setTimeout(30_000);
    await page.addInitScript(() => {
      window.localStorage.setItem("hexokit-sidebar-open", "false");
    });
    await mockLinearAuth(page, {
      initialAccounts: [sampleShllAccount()],
      oauthClientIDConfigured: true,
    });

    await page.goto(`/${PLAN_SERVER}?settings=hosts/linear`);
    const dialog = page.getByRole("dialog", { name: "Settings" });
    const card = dialog.getByTestId("settings-linear-auth-card");
    await expect(card).toBeVisible({ timeout: READY_TIMEOUT });
    await expect(card.getByTestId("linear-account-row-shllai")).toBeVisible();

    // Add second account via Personal API Key on mobile.
    await card.getByTestId("linear-api-key-toggle").click();
    const keyInput = card.getByTestId("linear-api-key-input");
    await keyInput.fill("lin_api_mobile_secret_1234567890");
    await card.getByTestId("linear-api-key-submit").click();
    await expect(keyInput).toHaveValue("");
    await expect(card.getByTestId("linear-account-row-acme")).toBeVisible();

    // Check zero horizontal overflow on mobile Settings dialog.
    const settingsOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth > window.innerWidth,
    );
    expect(settingsOverflow).toBe(false);

    // Close Settings, open mobile drawer, verify multi-org badges.
    await dialog.getByRole("button", { name: "Close settings" }).click();
    await page.getByRole("button", { name: "Toggle navigation" }).click();
    const drawer = page.getByRole("dialog");
    await expect(drawer.getByTestId(`sidebar-plan-org-${PLAN_ID}`)).toHaveText("shllai");
    await expect(drawer.getByTestId(`sidebar-plan-org-${ACME_PLAN_ID}`)).toHaveText("acme");

    // Navigate to Plan DAG on mobile and verify mobile org pill.
    await drawer.getByTestId(`sidebar-plan-item-${PLAN_ID}`).getByRole("link").click();
    await expect(page).toHaveURL(new RegExp(`/plan/${PLAN_ID}$`));
    await expect(page.getByTestId("mobile-plan-org-badge")).toHaveText("shllai");

    const planOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth > window.innerWidth,
    );
    expect(planOverflow).toBe(false);
  });
});
