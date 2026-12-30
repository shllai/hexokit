import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { LinearAccountMetadata, LinearAuthStatus } from "@/api/client";
import { LinearAuthSettingsCard, type LinearAuthRegistry } from "./settings-linear-auth";

const apiMocks = vi.hoisted(() => ({
  getLinearAuthStatus: vi.fn(),
  saveLinearAPIKey: vi.fn(),
  startLinearOAuth: vi.fn(),
  completeLinearOAuth: vi.fn(),
  removeLinearAccount: vi.fn(),
}));

vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  getLinearAuthStatus: apiMocks.getLinearAuthStatus,
  saveLinearAPIKey: apiMocks.saveLinearAPIKey,
  startLinearOAuth: apiMocks.startLinearOAuth,
  completeLinearOAuth: apiMocks.completeLinearOAuth,
  removeLinearAccount: apiMocks.removeLinearAccount,
}));

vi.mock("@/contexts/session-context", () => ({
  usePlansGen: () => 0,
}));

function makeRegistry(
  initial: Record<string, unknown> = {},
  commitImpl?: (key: string, value: string | boolean | null) => Promise<void>,
): LinearAuthRegistry & { commits: [string, unknown][] } {
  const values: Record<string, unknown> = {
    "linear.oauth_client_id": "",
    "linear.oauth_redirect_uri": "",
    ...initial,
  };
  const commits: [string, unknown][] = [];
  return {
    commits,
    settingValue: (key) => values[key] ?? null,
    commitSetting: vi.fn(async (key, value) => {
      commits.push([key, value]);
      if (commitImpl) await commitImpl(key, value);
      values[key] = value;
    }),
  };
}

function makeStatus(overrides: Partial<LinearAuthStatus> = {}): LinearAuthStatus {
  return {
    configured: false,
    env_override: false,
    oauth_client_id_configured: true,
    using_default_oauth_app: true,
    oauth_redirect_uri: "https://shll.ai/oauth/linear/callback/",
    accounts: [],
    ...overrides,
  };
}

function makeAccount(overrides: Partial<LinearAccountMetadata> = {}): LinearAccountMetadata {
  return {
    org_id: "org-1",
    org_slug: "shllai",
    org_name: "shll.ai",
    viewer_email: "dev@shll.ai",
    auth_kind: "oauth",
    source: "accounts",
    removable: true,
    ...overrides,
  };
}

describe("LinearAuthSettingsCard", () => {
  const openSpy = vi.fn();

  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.clear();
    sessionStorage.clear();
    window.history.replaceState(null, "", "/");
    vi.spyOn(window, "open").mockImplementation(openSpy);
    apiMocks.getLinearAuthStatus.mockResolvedValue(makeStatus());
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    window.history.replaceState(null, "", "/");
  });

  it("renders connected accounts with org name/slug, email, auth badges (OAuth / API key / env), OAuth expiry, and rate-limit headroom", async () => {
    const futureExpiry = new Date(Date.now() + 6 * 3_600_000).toISOString();
    const futureReset = new Date(Date.now() + 25 * 60_000).toISOString();
    apiMocks.getLinearAuthStatus.mockResolvedValue(
      makeStatus({
        configured: true,
        env_override: true,
        oauth_client_id_configured: true,
        accounts: [
          makeAccount({
            org_slug: "shllai",
            org_name: "shll.ai",
            viewer_email: "alice@shll.ai",
            auth_kind: "oauth",
            source: "accounts",
            removable: true,
            expires_at: futureExpiry,
            has_refresh_token: true,
            rate_limit: {
              limit: 1500,
              remaining: 1420,
              has_quota: true,
              reset_at: futureReset,
            },
          }),
          makeAccount({
            org_slug: "acme",
            org_name: "Acme Corp",
            viewer_email: "ops@acme.com",
            auth_kind: "api_key",
            source: "accounts",
            removable: true,
            rate_limit: {
              limit: 1500,
              remaining: 120,
              has_quota: true,
              reset_at: futureReset,
            },
          }),
          makeAccount({
            org_slug: "env",
            org_name: "",
            viewer_email: "",
            auth_kind: "api_key",
            source: "env",
            removable: false,
          }),
        ],
      }),
    );

    render(<LinearAuthSettingsCard registry={makeRegistry()} />);

    expect(await screen.findByTestId("linear-account-row-shllai")).toBeInTheDocument();
    expect(screen.getByTestId("linear-auth-count")).toHaveTextContent("3 connected");

    const shllRow = screen.getByTestId("linear-account-row-shllai");
    expect(shllRow).toHaveTextContent("shll.ai");
    expect(shllRow).toHaveTextContent("shllai");
    expect(within(shllRow).getByTestId("linear-account-viewer-shllai")).toHaveTextContent("alice@shll.ai");
    expect(within(shllRow).getByTestId("linear-account-auth-badge-shllai")).toHaveTextContent("OAuth");
    expect(within(shllRow).getByTestId("linear-account-expiry-shllai")).toHaveTextContent(/Expires in \d+h · auto-refresh/);
    const shllRL = within(shllRow).getByTestId("linear-account-ratelimit-shllai");
    expect(shllRL).toHaveTextContent("1,420 / 1,500");
    expect(within(shllRL).getByRole("progressbar")).toHaveAttribute("aria-valuenow", "1420");
    expect(within(shllRL).getByRole("progressbar")).toHaveAttribute("aria-valuemax", "1500");
    expect(within(shllRL).getByTestId("linear-account-ratelimit-reset-shllai")).toHaveTextContent(/Resets in \d+m/);

    const acmeRow = screen.getByTestId("linear-account-row-acme");
    expect(within(acmeRow).getByTestId("linear-account-auth-badge-acme")).toHaveTextContent("API key");
    expect(within(acmeRow).getByTestId("linear-account-ratelimit-acme")).toHaveTextContent("120 / 1,500");

    const envRow = screen.getByTestId("linear-account-row-env");
    expect(within(envRow).getByTestId("linear-account-auth-badge-env")).toHaveTextContent("env");
    expect(within(envRow).getByTestId("linear-account-readonly-env")).toHaveTextContent("LINEAR_API_KEY");
    expect(within(envRow).queryByTestId("linear-account-disconnect-env")).not.toBeInTheDocument();
  });

  it("starts OAuth immediately with zero setup, auto-focuses the shll.ai paste-callback box, supports cancel & completion, and exposes collapsed Custom OAuth app overrides", async () => {
    const registry = makeRegistry();
    apiMocks.startLinearOAuth.mockResolvedValue({
      authorize_url: "https://linear.app/oauth/authorize?client_id=d589592c7c30a8d3e8712eee9bd6f70b&state=st_abc",
      state: "st_abc",
      redirect_uri: "https://shll.ai/oauth/linear/callback/",
      expires_at: new Date(Date.now() + 600_000).toISOString(),
    });
    apiMocks.completeLinearOAuth.mockResolvedValue(
      makeAccount({ org_slug: "shllai", org_name: "shll.ai", auth_kind: "oauth" }),
    );

    render(<LinearAuthSettingsCard registry={registry} />);
    await screen.findByTestId("linear-accounts-empty");

    // Custom OAuth app overrides start collapsed so default connect is zero-config.
    expect(screen.queryByTestId("linear-oauth-custom-panel")).not.toBeInTheDocument();

    // Clicking Connect works immediately without entering any Client ID.
    fireEvent.click(screen.getByTestId("linear-oauth-connect-btn"));

    await waitFor(() => expect(apiMocks.startLinearOAuth).toHaveBeenCalledWith({}));
    expect(openSpy).toHaveBeenCalledWith(
      "https://linear.app/oauth/authorize?client_id=d589592c7c30a8d3e8712eee9bd6f70b&state=st_abc",
      "_blank",
      "noopener,noreferrer",
    );

    // Pending 2-step panel renders and auto-focuses the callback paste input.
    const pending = await screen.findByTestId("linear-oauth-pending");
    expect(within(pending).getByTestId("linear-oauth-authorize-link")).toHaveAttribute(
      "href",
      "https://linear.app/oauth/authorize?client_id=d589592c7c30a8d3e8712eee9bd6f70b&state=st_abc",
    );
    const callbackInput = screen.getByTestId("linear-oauth-callback-input");
    expect(document.activeElement).toBe(callbackInput);

    // Cancellation dismisses pending panel cleanly.
    fireEvent.click(screen.getByTestId("linear-oauth-cancel-btn"));
    expect(screen.queryByTestId("linear-oauth-pending")).not.toBeInTheDocument();

    // Restart and complete via shll.ai pasted callback URL.
    fireEvent.click(screen.getByTestId("linear-oauth-connect-btn"));
    await screen.findByTestId("linear-oauth-pending");

    fireEvent.change(screen.getByTestId("linear-oauth-callback-input"), {
      target: { value: "https://shll.ai/oauth/linear/callback/?code=code_99&state=st_abc" },
    });
    apiMocks.getLinearAuthStatus.mockResolvedValueOnce(
      makeStatus({
        configured: true,
        accounts: [makeAccount({ org_slug: "shllai", org_name: "shll.ai", auth_kind: "oauth" })],
      }),
    );
    fireEvent.click(screen.getByTestId("linear-oauth-complete-btn"));

    await waitFor(() =>
      expect(apiMocks.completeLinearOAuth).toHaveBeenCalledWith({
        callback_url: "https://shll.ai/oauth/linear/callback/?code=code_99&state=st_abc",
        state: "st_abc",
      }),
    );
    await waitFor(() => expect(screen.queryByTestId("linear-oauth-pending")).not.toBeInTheDocument());
    expect(await screen.findByTestId("linear-account-row-shllai")).toBeInTheDocument();
    expect(screen.getByTestId("linear-auth-notice")).toHaveTextContent("Connected shll.ai via OAuth.");

    // Expand Custom OAuth app to save org-private client_id and redirect_uri overrides.
    fireEvent.click(screen.getByTestId("linear-oauth-custom-toggle"));
    expect(screen.getByTestId("linear-oauth-custom-panel")).toBeInTheDocument();
    fireEvent.change(screen.getByTestId("linear-oauth-client-id-input"), {
      target: { value: "lin_private_client" },
    });
    fireEvent.change(screen.getByTestId("linear-oauth-redirect-uri-input"), {
      target: { value: "https://auth.corp.example/linear/cb" },
    });
    apiMocks.getLinearAuthStatus.mockResolvedValueOnce(
      makeStatus({
        configured: true,
        using_default_oauth_app: false,
        oauth_redirect_uri: "https://auth.corp.example/linear/cb",
        accounts: [makeAccount({ org_slug: "shllai", org_name: "shll.ai", auth_kind: "oauth" })],
      }),
    );
    fireEvent.click(screen.getByTestId("linear-oauth-custom-save"));

    await waitFor(() => {
      expect(registry.commits).toContainEqual(["linear.oauth_client_id", "lin_private_client"]);
      expect(registry.commits).toContainEqual(["linear.oauth_redirect_uri", "https://auth.corp.example/linear/cb"]);
    });
    expect(await screen.findByTestId("linear-custom-oauth-badge")).toHaveTextContent("Custom app");

    // Clear Custom OAuth app overrides back to null -> resets to built-in HexoKit app.
    fireEvent.click(screen.getByTestId("linear-oauth-custom-toggle"));
    fireEvent.change(screen.getByTestId("linear-oauth-client-id-input"), { target: { value: "" } });
    fireEvent.change(screen.getByTestId("linear-oauth-redirect-uri-input"), { target: { value: "" } });
    apiMocks.getLinearAuthStatus.mockResolvedValueOnce(
      makeStatus({
        configured: true,
        using_default_oauth_app: true,
        oauth_redirect_uri: "https://shll.ai/oauth/linear/callback/",
        accounts: [makeAccount({ org_slug: "shllai", org_name: "shll.ai", auth_kind: "oauth" })],
      }),
    );
    fireEvent.click(screen.getByTestId("linear-oauth-custom-save"));

    await waitFor(() => {
      expect(registry.commits).toContainEqual(["linear.oauth_client_id", null]);
      expect(registry.commits).toContainEqual(["linear.oauth_redirect_uri", null]);
    });
    expect(screen.getByTestId("linear-auth-notice")).toHaveTextContent(
      "Reset Linear OAuth to built-in HexoKit app.",
    );
    await waitFor(() =>
      expect(screen.queryByTestId("linear-custom-oauth-badge")).not.toBeInTheDocument(),
    );
  });

  it("completes OAuth via same-origin popup postMessage, ignores cross-origin messages, surfaces popup errors, and identifies same-org reconnect", async () => {
    const expiredAt = new Date(Date.now() - 3_600_000).toISOString();
    apiMocks.getLinearAuthStatus.mockResolvedValueOnce(
      makeStatus({
        configured: true,
        oauth_client_id_configured: true,
        accounts: [
          makeAccount({
            org_slug: "shllai",
            org_name: "shll.ai",
            auth_kind: "oauth",
            expired: true,
            expires_at: expiredAt,
            has_refresh_token: false,
          }),
        ],
      }),
    );
    apiMocks.startLinearOAuth.mockResolvedValue({
      authorize_url: "https://linear.app/oauth/authorize?state=st_popup",
      state: "st_popup",
      redirect_uri: "http://127.0.0.1:6123/api/linear/auth/oauth/callback",
      expires_at: new Date(Date.now() + 600_000).toISOString(),
    });

    render(<LinearAuthSettingsCard registry={makeRegistry()} />);
    await screen.findByTestId("linear-account-row-shllai");
    expect(screen.getByTestId("linear-account-expiry-shllai")).toHaveTextContent("Token expired — reconnect");

    // Expired OAuth account exposes one-click Reconnect button.
    fireEvent.click(screen.getByTestId("linear-account-reconnect-shllai"));
    await screen.findByTestId("linear-oauth-pending");

    // Cross-origin message must be ignored.
    act(() => {
      window.dispatchEvent(
        new MessageEvent("message", {
          origin: "https://evil.example",
          data: { type: "hexokit:linear-oauth", ok: true, org_slug: "evil" },
        }),
      );
    });
    expect(screen.getByTestId("linear-oauth-pending")).toBeInTheDocument();

    // Same-origin error message surfaces auth error without clearing accounts.
    act(() => {
      window.dispatchEvent(
        new MessageEvent("message", {
          origin: window.location.origin,
          data: { type: "hexokit:linear-oauth", ok: false, error: "access_denied: user canceled" },
        }),
      );
    });
    expect(screen.getByRole("alert")).toHaveTextContent("access_denied: user canceled");

    apiMocks.getLinearAuthStatus.mockResolvedValueOnce(
      makeStatus({
        configured: true,
        oauth_client_id_configured: true,
        accounts: [
          makeAccount({
            org_slug: "shllai",
            org_name: "shll.ai",
            expired: false,
            expires_at: new Date(Date.now() + 10 * 3_600_000).toISOString(),
            has_refresh_token: true,
          }),
        ],
      }),
    );

    // Same-origin success for an already-connected org clearly identifies reconnect.
    act(() => {
      window.dispatchEvent(
        new MessageEvent("message", {
          origin: window.location.origin,
          data: { type: "hexokit:linear-oauth", ok: true, org_slug: "shllai", org_name: "shll.ai" },
        }),
      );
    });

    await waitFor(() => expect(screen.queryByTestId("linear-oauth-pending")).not.toBeInTheDocument());
    expect(screen.getByTestId("linear-auth-notice")).toHaveTextContent(
      "Reconnected shll.ai via OAuth (updated existing credentials).",
    );
  });

  it("surfaces ?linear_error from a non-popup OAuth redirect and strips it from the URL", async () => {
    window.history.replaceState(null, "", "/?settings=connections&linear_error=access_denied%3A+org+restricted");
    render(<LinearAuthSettingsCard registry={makeRegistry()} />);

    expect(await screen.findByRole("alert")).toHaveTextContent("access_denied: org restricted");
    expect(window.location.search).toBe("?settings=connections");
  });

  it("saves a write-only Personal API key, clears the password input immediately, never persists or displays the secret, and surfaces auth failures", async () => {
    const secret = "lin_api_super_secret_token_987654321";
    apiMocks.saveLinearAPIKey
      .mockRejectedValueOnce(new Error("Linear verification failed: HTTP 401"))
      .mockResolvedValueOnce(
        makeAccount({ org_slug: "acme", org_name: "Acme Corp", auth_kind: "api_key", viewer_email: "dev@acme.com" }),
      );

    render(<LinearAuthSettingsCard registry={makeRegistry()} />);
    await screen.findByTestId("linear-accounts-empty");

    // Collapsible API key section starts collapsed.
    expect(screen.queryByTestId("linear-api-key-form")).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId("linear-api-key-toggle"));

    const input = screen.getByTestId("linear-api-key-input");
    expect(input).toHaveAttribute("type", "password");
    fireEvent.change(input, { target: { value: "lin_api_bad_key_1234567890" } });
    fireEvent.click(screen.getByTestId("linear-api-key-submit"));

    expect(await screen.findByRole("alert")).toHaveTextContent("Linear verification failed: HTTP 401");

    fireEvent.change(input, { target: { value: secret } });
    apiMocks.getLinearAuthStatus.mockResolvedValueOnce(
      makeStatus({
        configured: true,
        accounts: [
          makeAccount({
            org_slug: "acme",
            org_name: "Acme Corp",
            auth_kind: "api_key",
            viewer_email: "dev@acme.com",
          }),
        ],
      }),
    );

    fireEvent.click(screen.getByTestId("linear-api-key-submit"));

    await waitFor(() => expect(apiMocks.saveLinearAPIKey).toHaveBeenCalledWith(secret));
    await waitFor(() => expect(input).toHaveValue(""));
    expect(await screen.findByTestId("linear-account-row-acme")).toBeInTheDocument();
    expect(document.body.textContent).not.toContain(secret);
    expect(JSON.stringify(localStorage)).not.toContain(secret);
    expect(JSON.stringify(sessionStorage)).not.toContain(secret);
  });

  it("requires inline confirmation before disconnecting an account and leaves other orgs untouched", async () => {
    const shll = makeAccount({ org_slug: "shllai", org_name: "shll.ai" });
    const acme = makeAccount({ org_slug: "acme", org_name: "Acme Corp", auth_kind: "api_key" });
    apiMocks.getLinearAuthStatus.mockResolvedValue(
      makeStatus({ configured: true, accounts: [shll, acme] }),
    );
    apiMocks.removeLinearAccount.mockResolvedValue(
      makeStatus({ configured: true, accounts: [shll] }),
    );

    render(<LinearAuthSettingsCard registry={makeRegistry()} />);
    await screen.findByTestId("linear-account-row-acme");

    // Click Disconnect -> shows inline confirm, does NOT call remove yet.
    fireEvent.click(screen.getByTestId("linear-account-disconnect-acme"));
    expect(apiMocks.removeLinearAccount).not.toHaveBeenCalled();
    expect(screen.getByTestId("linear-account-confirm-box-acme")).toBeInTheDocument();

    // Cancel dismisses confirmation cleanly.
    fireEvent.click(screen.getByTestId("linear-account-cancel-disconnect-acme"));
    expect(screen.queryByTestId("linear-account-confirm-box-acme")).not.toBeInTheDocument();
    expect(apiMocks.removeLinearAccount).not.toHaveBeenCalled();

    // Confirm calls removeLinearAccount and updates the rendered list.
    fireEvent.click(screen.getByTestId("linear-account-disconnect-acme"));
    fireEvent.click(screen.getByTestId("linear-account-confirm-disconnect-acme"));

    await waitFor(() => expect(apiMocks.removeLinearAccount).toHaveBeenCalledWith("acme"));
    await waitFor(() => expect(screen.queryByTestId("linear-account-row-acme")).not.toBeInTheDocument());
    expect(screen.getByTestId("linear-account-row-shllai")).toBeInTheDocument();
    expect(screen.getByTestId("linear-auth-count")).toHaveTextContent("1 connected");
  });
});
