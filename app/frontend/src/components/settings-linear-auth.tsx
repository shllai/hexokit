import { useCallback, useEffect, useRef, useState } from "react";
import {
  completeLinearOAuth,
  removeLinearAccount,
  saveLinearAPIKey,
  startLinearOAuth,
  type LinearAccountMetadata,
  type LinearOAuthStartResponse,
  type LinearRateLimitState,
} from "@/api/client";
import type { SettingsRegistry } from "@/components/settings-registry-seam";
import { settingsButtonClass, SETTINGS_CONTROL_H } from "@/components/settings-controls";
import { ScopeRow } from "@/components/settings-scope-mark";
import { TextSettingError, textSettingInputClass } from "@/components/text-setting-core";
import { notifyLinearAuthChanged, useLinearAuthStatus } from "@/hooks/use-linear-auth";
import { SETTINGS_PLACES, settingsAnchorPath } from "@/lib/settings-address";

export type LinearAuthRegistry = Pick<SettingsRegistry, "settingValue" | "commitSetting">;

const ZERO_YEAR_FLOOR_MS = Date.UTC(1971, 0, 1);

function parseValidTimestampMs(iso: string | undefined): number | null {
  if (!iso) return null;
  const ms = Date.parse(iso);
  if (!Number.isFinite(ms) || ms < ZERO_YEAR_FLOOR_MS) return null;
  return ms;
}

export function formatRelativeDuration(targetMs: number, nowMs: number): string {
  const diffSec = Math.round((targetMs - nowMs) / 1000);
  if (diffSec <= 0) return "now";
  if (diffSec < 60) return `${diffSec}s`;
  const diffMin = Math.round(diffSec / 60);
  if (diffMin < 60) return `${diffMin}m`;
  const diffHr = Math.round(diffMin / 60);
  if (diffHr < 48) return `${diffHr}h`;
  const diffDay = Math.round(diffHr / 24);
  return `${diffDay}d`;
}

function authBadgeMeta(account: LinearAccountMetadata): {
  label: string;
  className: string;
  title: string;
} {
  if (account.source === "env") {
    return {
      label: "env",
      className: "border-signal-yellow/50 bg-signal-yellow/10 text-signal-yellow",
      title: "Configured via LINEAR_API_KEY environment variable",
    };
  }
  if (account.auth_kind === "oauth") {
    return {
      label: "OAuth",
      className: "border-accent-green/50 bg-accent-green/10 text-accent-green",
      title: "Connected via Linear OAuth 2.0",
    };
  }
  return {
    label: "API key",
    className: "border-border bg-bg-inset text-text-secondary",
    title: "Connected via Personal API key",
  };
}

function describeOAuthExpiry(account: LinearAccountMetadata, nowMs: number): {
  text: string;
  tone: "normal" | "warn" | "error";
  title?: string;
} | null {
  if (account.auth_kind !== "oauth") return null;
  const expMs = parseValidTimestampMs(account.expires_at);
  if (account.expired || (expMs !== null && expMs <= nowMs)) {
    return {
      text: account.has_refresh_token ? "Token expired (auto-renews)" : "Token expired — reconnect",
      tone: account.has_refresh_token ? "warn" : "error",
      title: account.expires_at,
    };
  }
  if (expMs === null) return null;
  const rel = formatRelativeDuration(expMs, nowMs);
  return {
    text: account.has_refresh_token ? `Expires in ${rel} · auto-refresh` : `Expires in ${rel}`,
    tone: expMs - nowMs < 3_600_000 ? "warn" : "normal",
    title: account.expires_at,
  };
}

function hasVisibleRateLimit(rl: LinearRateLimitState | undefined): rl is LinearRateLimitState {
  if (!rl) return false;
  return Boolean((rl.limit && rl.limit > 0) || rl.has_quota || parseValidTimestampMs(rl.paused_until));
}

function RateLimitHeadroom({
  orgSlug,
  rateLimit,
  nowMs,
}: {
  orgSlug: string;
  rateLimit: LinearRateLimitState;
  nowMs: number;
}) {
  const limit = rateLimit.limit ?? 0;
  const remaining = Math.max(0, rateLimit.remaining ?? 0);
  const pct = limit > 0 ? Math.max(0, Math.min(100, Math.round((remaining / limit) * 100))) : 0;
  const pausedMs = parseValidTimestampMs(rateLimit.paused_until);
  const isPaused = pausedMs !== null && pausedMs > nowMs;
  const resetMs = parseValidTimestampMs(rateLimit.reset_at) ?? pausedMs;

  const barColor =
    isPaused || (limit > 0 && pct <= 10)
      ? "bg-signal-red"
      : limit > 0 && pct <= 25
        ? "bg-signal-yellow"
        : "bg-accent-green";

  const readoutText =
    limit > 0
      ? `${remaining.toLocaleString()} / ${limit.toLocaleString()}`
      : `${remaining.toLocaleString()} remaining`;

  const resetText =
    resetMs !== null
      ? isPaused
        ? `Paused · resets in ${formatRelativeDuration(resetMs, nowMs)}`
        : `Resets in ${formatRelativeDuration(resetMs, nowMs)}`
      : null;

  return (
    <div
      data-testid={`linear-account-ratelimit-${orgSlug}`}
      className="mt-1.5 flex flex-col gap-1"
    >
      <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 text-[10px] font-mono text-text-secondary tabular-nums">
        <span>
          Quota: <span className="text-text-primary">{readoutText}</span>
        </span>
        {resetText && (
          <span
            data-testid={`linear-account-ratelimit-reset-${orgSlug}`}
            title={rateLimit.reset_at || rateLimit.paused_until}
            className={isPaused ? "text-signal-red" : "text-text-secondary"}
          >
            {resetText}
          </span>
        )}
      </div>
      {limit > 0 && (
        <div
          role="progressbar"
          aria-label={`Linear rate limit headroom for ${orgSlug}`}
          aria-valuemin={0}
          aria-valuemax={limit}
          aria-valuenow={remaining}
          className="h-1.5 w-full overflow-hidden rounded-full bg-bg-inset border border-border/60"
        >
          <div
            className={`h-full transition-all ${barColor}`}
            style={{ width: `${pct}%` }}
          />
        </div>
      )}
    </div>
  );
}

function AccountRow({
  account,
  nowMs,
  confirming,
  disconnecting,
  startingOAuth,
  onReconnect,
  onStartConfirm,
  onCancelConfirm,
  onConfirmDisconnect,
}: {
  account: LinearAccountMetadata;
  nowMs: number;
  confirming: boolean;
  disconnecting: boolean;
  startingOAuth: boolean;
  onReconnect: () => void;
  onStartConfirm: () => void;
  onCancelConfirm: () => void;
  onConfirmDisconnect: () => void;
}) {
  const badge = authBadgeMeta(account);
  const expiry = describeOAuthExpiry(account, nowMs);
  const displayName = account.org_name || account.org_slug;
  const showSlugChip = Boolean(account.org_name && account.org_name.toLowerCase() !== account.org_slug.toLowerCase());
  const needsReconnect = account.removable && expiry?.tone === "error";

  return (
    <li
      data-testid={`linear-account-row-${account.org_slug}`}
      className="rounded border border-border/80 bg-bg-card px-2.5 py-2"
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-xs font-medium text-text-primary break-words">
              {displayName}
            </span>
            {showSlugChip && (
              <span className="rounded border border-border/70 bg-bg-inset px-1 py-px font-mono text-[10px] text-text-secondary">
                {account.org_slug}
              </span>
            )}
            <span
              data-testid={`linear-account-auth-badge-${account.org_slug}`}
              title={badge.title}
              className={`rounded border px-1.5 py-px font-mono text-[10px] font-medium ${badge.className}`}
            >
              {badge.label}
            </span>
          </div>

          {(account.viewer_email || account.viewer_name) && (
            <div
              data-testid={`linear-account-viewer-${account.org_slug}`}
              className="mt-0.5 text-[11px] text-text-secondary break-all"
            >
              {account.viewer_email || account.viewer_name}
            </div>
          )}

          {expiry && (
            <div
              data-testid={`linear-account-expiry-${account.org_slug}`}
              title={expiry.title}
              className={`mt-0.5 text-[10px] font-mono ${
                expiry.tone === "error"
                  ? "text-signal-red"
                  : expiry.tone === "warn"
                    ? "text-signal-yellow"
                    : "text-text-secondary"
              }`}
            >
              {expiry.text}
            </div>
          )}
        </div>

        <div className="flex shrink-0 flex-wrap items-center gap-1.5">
          {!account.removable ? (
            <span
              data-testid={`linear-account-readonly-${account.org_slug}`}
              className="text-[10px] font-mono text-text-secondary"
              title="Managed by LINEAR_API_KEY environment variable"
            >
              LINEAR_API_KEY
            </span>
          ) : confirming ? (
            <div
              data-testid={`linear-account-confirm-box-${account.org_slug}`}
              className="flex flex-wrap items-center gap-1.5"
            >
              <span className="text-[10px] text-text-secondary">Disconnect?</span>
              <button
                type="button"
                data-testid={`linear-account-confirm-disconnect-${account.org_slug}`}
                disabled={disconnecting}
                onClick={onConfirmDisconnect}
                className={`${SETTINGS_CONTROL_H} px-2 rounded border border-signal-red/60 bg-signal-red/10 text-signal-red hover:bg-signal-red/20 disabled:opacity-50 text-xs transition-colors cursor-pointer`}
              >
                {disconnecting ? "Disconnecting…" : "Confirm"}
              </button>
              <button
                type="button"
                data-testid={`linear-account-cancel-disconnect-${account.org_slug}`}
                disabled={disconnecting}
                onClick={onCancelConfirm}
                className={settingsButtonClass}
              >
                Cancel
              </button>
            </div>
          ) : (
            <>
              {needsReconnect && (
                <button
                  type="button"
                  data-testid={`linear-account-reconnect-${account.org_slug}`}
                  disabled={startingOAuth}
                  onClick={onReconnect}
                  className={`${SETTINGS_CONTROL_H} px-2 rounded border border-accent-green/60 bg-accent-green/10 text-accent-green hover:bg-accent-green/20 disabled:opacity-50 text-xs transition-colors cursor-pointer`}
                >
                  Reconnect
                </button>
              )}
              <button
                type="button"
                data-testid={`linear-account-disconnect-${account.org_slug}`}
                onClick={onStartConfirm}
                className={settingsButtonClass}
              >
                Disconnect
              </button>
            </>
          )}
        </div>
      </div>

      {hasVisibleRateLimit(account.rate_limit) && (
        <RateLimitHeadroom
          orgSlug={account.org_slug}
          rateLimit={account.rate_limit}
          nowMs={nowMs}
        />
      )}
    </li>
  );
}

/**
 * Multi-account Linear authentication card in Settings → Hosts → Connections
 * alongside `OpenAIMCPDisclosure`. Works out of the box with HexoKit's built-in
 * public PKCE Linear OAuth app and the static `https://shll.ai/oauth/linear/callback/`
 * copy-paste flow, with collapsed org-private Custom OAuth app overrides,
 * write-only Personal API keys, live per-org rate-limit headroom, same-org
 * reconnect detection, and inline-confirmed Disconnect.
 */
export function LinearAuthSettingsCard({ registry }: { registry: LinearAuthRegistry }) {
  const { status, accounts, loading, error: loadError, refresh, setStatus } = useLinearAuthStatus(true);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const accountsRef = useRef<LinearAccountMetadata[]>(accounts);
  accountsRef.current = accounts;
  const callbackInputRef = useRef<HTMLInputElement | null>(null);

  const registryClientID = registry.settingValue("linear.oauth_client_id");
  const savedClientID = typeof registryClientID === "string" ? registryClientID.trim() : "";
  const registryRedirectURI = registry.settingValue("linear.oauth_redirect_uri");
  const savedRedirectURI = typeof registryRedirectURI === "string" ? registryRedirectURI.trim() : "";
  const usingDefaultOAuth = status ? (status.using_default_oauth_app ?? !savedClientID) : !savedClientID;

  const [clientIDDraft, setClientIDDraft] = useState(savedClientID);
  const [redirectURIDraft, setRedirectURIDraft] = useState(savedRedirectURI);
  const [showCustomOAuth, setShowCustomOAuth] = useState(false);
  const [savingCustomOAuth, setSavingCustomOAuth] = useState(false);
  const [customOAuthError, setCustomOAuthError] = useState("");

  const [startingOAuth, setStartingOAuth] = useState(false);
  const [pendingOAuth, setPendingOAuth] = useState<LinearOAuthStartResponse | null>(null);
  const [callbackInput, setCallbackInput] = useState("");
  const [completingOAuth, setCompletingOAuth] = useState(false);
  const [oauthError, setOAuthError] = useState("");

  const [apiKeyOpen, setApiKeyOpen] = useState(false);
  const [apiKeyDraft, setApiKeyDraft] = useState("");
  const [savingAPIKey, setSavingAPIKey] = useState(false);
  const [apiKeyError, setApiKeyError] = useState("");

  const [confirmSlug, setConfirmSlug] = useState<string | null>(null);
  const [disconnectingSlug, setDisconnectingSlug] = useState<string | null>(null);
  const [disconnectError, setDisconnectError] = useState("");

  const [notice, setNotice] = useState("");

  // Sync custom OAuth drafts when registry updates externally.
  useEffect(() => {
    setClientIDDraft((prev) => (prev === "" ? savedClientID : prev));
  }, [savedClientID]);

  useEffect(() => {
    setRedirectURIDraft((prev) => (prev === "" ? savedRedirectURI : prev));
  }, [savedRedirectURI]);

  // Focus the paste input as soon as the 2-step pending panel appears.
  useEffect(() => {
    if (pendingOAuth) {
      callbackInputRef.current?.focus();
    }
  }, [pendingOAuth]);

  // Periodically update relative timestamps (reset countdowns / expiry).
  useEffect(() => {
    const id = window.setInterval(() => setNowMs(Date.now()), 30_000);
    return () => window.clearInterval(id);
  }, []);

  // Surface ?linear_error=... from a non-popup OAuth callback redirect, then clean URL.
  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const errParam = params.get("linear_error");
    if (!errParam) return;
    setOAuthError(errParam);
    params.delete("linear_error");
    const nextSearch = params.toString();
    const nextURL = `${window.location.pathname}${nextSearch ? `?${nextSearch}` : ""}${window.location.hash}`;
    try {
      window.history.replaceState(window.history.state, "", nextURL);
    } catch {
      // Ignore history errors in non-browser environments.
    }
  }, []);

  const isExistingOrg = useCallback((orgSlug: string | undefined): boolean => {
    const normalized = (orgSlug ?? "").trim().toLowerCase();
    if (!normalized) return false;
    return accountsRef.current.some((a) => a.org_slug.toLowerCase() === normalized);
  }, []);

  // Listen for OAuth popup completion postMessage from /api/linear/auth/oauth/callback.
  useEffect(() => {
    const onMessage = (event: MessageEvent) => {
      if (event.origin !== window.location.origin) return;
      const data = event.data as
        | { type?: unknown; ok?: unknown; org_slug?: unknown; org_name?: unknown; error?: unknown }
        | null
        | undefined;
      if (!data || data.type !== "hexokit:linear-oauth") return;
      if (data.ok === true) {
        setPendingOAuth(null);
        setCallbackInput("");
        setOAuthError("");
        const slug = typeof data.org_slug === "string" ? data.org_slug : "";
        const label =
          (typeof data.org_name === "string" && data.org_name) ||
          slug ||
          "Linear";
        const reconnected = isExistingOrg(slug);
        setNotice(
          reconnected
            ? `Reconnected ${label} via OAuth (updated existing credentials).`
            : `Connected ${label} via OAuth.`,
        );
        void refresh().then((next) => {
          notifyLinearAuthChanged(next ?? undefined);
        });
      } else {
        setOAuthError(
          typeof data.error === "string" && data.error
            ? data.error
            : "Linear OAuth authentication failed",
        );
      }
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [isExistingOrg, refresh]);

  const handleSaveCustomOAuth = useCallback(async () => {
    const trimmedClient = clientIDDraft.trim();
    const trimmedRedirect = redirectURIDraft.trim();
    setSavingCustomOAuth(true);
    setCustomOAuthError("");
    try {
      if (trimmedClient !== savedClientID) {
        await registry.commitSetting("linear.oauth_client_id", trimmedClient === "" ? null : trimmedClient);
      }
      if (trimmedRedirect !== savedRedirectURI) {
        await registry.commitSetting("linear.oauth_redirect_uri", trimmedRedirect === "" ? null : trimmedRedirect);
      }
      setNotice(
        trimmedClient || trimmedRedirect
          ? "Saved custom Linear OAuth app settings."
          : "Reset Linear OAuth to built-in HexoKit app.",
      );
      setShowCustomOAuth(false);
      await refresh();
    } catch (err: unknown) {
      setCustomOAuthError(
        err instanceof Error && err.message ? err.message : "Failed to save custom OAuth settings",
      );
    } finally {
      setSavingCustomOAuth(false);
    }
  }, [clientIDDraft, redirectURIDraft, refresh, registry, savedClientID, savedRedirectURI]);

  const handleStartOAuth = useCallback(async () => {
    setOAuthError("");
    setNotice("");
    const candidateClientID = clientIDDraft.trim() || savedClientID;
    const candidateRedirectURI = redirectURIDraft.trim() || savedRedirectURI;

    setStartingOAuth(true);
    try {
      if (candidateClientID && candidateClientID !== savedClientID) {
        try {
          await registry.commitSetting("linear.oauth_client_id", candidateClientID);
        } catch {
          // Proceed with explicit client_id override even if settings write fails.
        }
      }
      if (candidateRedirectURI && candidateRedirectURI !== savedRedirectURI) {
        try {
          await registry.commitSetting("linear.oauth_redirect_uri", candidateRedirectURI);
        } catch {
          // Proceed with explicit redirect_uri override even if settings write fails.
        }
      }
      const res = await startLinearOAuth({
        ...(candidateClientID ? { client_id: candidateClientID } : {}),
        ...(candidateRedirectURI ? { redirect_uri: candidateRedirectURI } : {}),
      });
      setPendingOAuth(res);
      setCallbackInput("");
      try {
        window.open(res.authorize_url, "_blank", "noopener,noreferrer");
      } catch {
        // Tab open may be blocked; pending panel provides direct link + paste box.
      }
    } catch (err: unknown) {
      setOAuthError(err instanceof Error && err.message ? err.message : "Failed to start Linear OAuth");
    } finally {
      setStartingOAuth(false);
    }
  }, [clientIDDraft, redirectURIDraft, registry, savedClientID, savedRedirectURI]);

  const handleCompleteOAuth = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault();
      const raw = callbackInput.trim();
      if (!raw || !pendingOAuth) return;
      setCompletingOAuth(true);
      setOAuthError("");
      setNotice("");
      try {
        const looksLikeURL = /^https?:\/\//i.test(raw) || raw.includes("code=") || raw.includes("error=");
        const payload = looksLikeURL
          ? { callback_url: raw, state: pendingOAuth.state }
          : { state: pendingOAuth.state, code: raw };
        const meta = await completeLinearOAuth(payload);
        const reconnected = isExistingOrg(meta.org_slug);
        setPendingOAuth(null);
        setCallbackInput("");
        const label = meta.org_name || meta.org_slug;
        setNotice(
          reconnected
            ? `Reconnected ${label} via OAuth (updated existing credentials).`
            : `Connected ${label} via OAuth.`,
        );
        const next = await refresh();
        notifyLinearAuthChanged(next ?? undefined);
      } catch (err: unknown) {
        setOAuthError(
          err instanceof Error && err.message ? err.message : "Failed to complete Linear OAuth",
        );
      } finally {
        setCompletingOAuth(false);
      }
    },
    [callbackInput, isExistingOrg, pendingOAuth, refresh],
  );

  const handleSaveAPIKey = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault();
      const key = apiKeyDraft.trim();
      if (!key) return;
      setSavingAPIKey(true);
      setApiKeyError("");
      setNotice("");
      try {
        const meta = await saveLinearAPIKey(key);
        const reconnected = isExistingOrg(meta.org_slug);
        setApiKeyDraft("");
        const label = meta.org_name || meta.org_slug;
        setNotice(
          reconnected
            ? `Reconnected ${label} via Personal API key (updated existing credentials).`
            : `Connected ${label} via Personal API key.`,
        );
        const next = await refresh();
        notifyLinearAuthChanged(next ?? undefined);
      } catch (err: unknown) {
        setApiKeyError(err instanceof Error && err.message ? err.message : "Failed to save API key");
      } finally {
        setSavingAPIKey(false);
      }
    },
    [apiKeyDraft, isExistingOrg, refresh],
  );

  const handleConfirmDisconnect = useCallback(
    async (orgSlug: string) => {
      setDisconnectingSlug(orgSlug);
      setDisconnectError("");
      setNotice("");
      try {
        const nextStatus = await removeLinearAccount(orgSlug);
        setStatus(nextStatus);
        setConfirmSlug(null);
        setNotice(`Disconnected ${orgSlug}.`);
        notifyLinearAuthChanged(nextStatus);
      } catch (err: unknown) {
        setDisconnectError(
          err instanceof Error && err.message ? err.message : `Failed to disconnect ${orgSlug}`,
        );
      } finally {
        setDisconnectingSlug(null);
      }
    },
    [setStatus],
  );

  const hasCustomOAuth = !usingDefaultOAuth || Boolean(savedRedirectURI);

  return (
    <ScopeRow
      scope="host"
      data-settings-anchor={settingsAnchorPath(SETTINGS_PLACES.linear)}
      className="py-2.5"
    >
      <div data-testid="settings-linear-auth-card" className="flex flex-col gap-2.5 min-w-0">
        {/* Card header */}
        <div className="flex flex-wrap items-baseline justify-between gap-2">
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <span className="text-xs font-medium text-text-primary">Linear accounts</span>
              <span
                data-testid="linear-auth-count"
                className="rounded border border-border bg-bg-inset px-1.5 py-px font-mono text-[10px] text-text-secondary tabular-nums"
              >
                {accounts.length === 0
                  ? "Not connected"
                  : `${accounts.length} connected`}
              </span>
              {hasCustomOAuth && (
                <span
                  data-testid="linear-custom-oauth-badge"
                  className="rounded border border-border/80 bg-bg-inset px-1.5 py-px font-mono text-[10px] text-text-secondary"
                >
                  Custom app
                </span>
              )}
            </div>
            <p className="mt-0.5 text-[11px] text-text-secondary">
              Connect one or more Linear workspaces to browse plans, track progress, and run Plan Machine across orgs.
            </p>
          </div>
          <button
            type="button"
            aria-expanded={showCustomOAuth}
            data-testid="linear-oauth-custom-toggle"
            onClick={() => {
              setShowCustomOAuth((v) => !v);
              setCustomOAuthError("");
            }}
            className="text-[10px] font-mono text-text-secondary hover:text-text-primary underline underline-offset-2 cursor-pointer"
          >
            {showCustomOAuth ? "Hide custom OAuth app" : "Custom OAuth app"}
          </button>
        </div>

        {/* Status notice / load error */}
        {notice && (
          <div
            data-testid="linear-auth-notice"
            role="status"
            className="rounded border border-accent-green/40 bg-accent-green/10 px-2.5 py-1.5 text-[11px] text-accent-green"
          >
            {notice}
          </div>
        )}
        {loadError && !status && (
          <TextSettingError error={loadError} />
        )}
        {disconnectError && (
          <TextSettingError error={disconnectError} />
        )}

        {/* Connected accounts list */}
        <div data-testid="linear-accounts-list">
          {accounts.length > 0 ? (
            <ul className="flex flex-col gap-1.5">
              {accounts.map((account) => (
                <AccountRow
                  key={`${account.source}:${account.org_slug}`}
                  account={account}
                  nowMs={nowMs}
                  confirming={confirmSlug === account.org_slug}
                  disconnecting={disconnectingSlug === account.org_slug}
                  startingOAuth={startingOAuth}
                  onReconnect={() => void handleStartOAuth()}
                  onStartConfirm={() => {
                    setDisconnectError("");
                    setConfirmSlug(account.org_slug);
                  }}
                  onCancelConfirm={() => setConfirmSlug(null)}
                  onConfirmDisconnect={() => void handleConfirmDisconnect(account.org_slug)}
                />
              ))}
            </ul>
          ) : (
            <div
              data-testid="linear-accounts-empty"
              className="rounded border border-dashed border-border/80 bg-bg-inset/40 px-2.5 py-2 text-[11px] text-text-secondary"
            >
              {loading ? "Loading Linear accounts…" : "No Linear accounts connected yet."}
            </div>
          )}
        </div>

        {/* Collapsed-by-default Custom OAuth app override panel */}
        {showCustomOAuth && (
          <div
            data-testid="linear-oauth-custom-panel"
            className="rounded border border-border/80 bg-bg-inset/50 px-2.5 py-2 flex flex-col gap-2"
          >
            <p className="text-[11px] text-text-secondary">
              Leave blank to use HexoKit&apos;s built-in public Linear OAuth app (
              <span className="font-mono">https://shll.ai/oauth/linear/callback/</span>
              ). Override only if your organization requires a private Linear OAuth app.
            </p>
            <div className="flex flex-col gap-1.5">
              <label htmlFor="settings-linear-oauth-client-id" className="text-[10px] font-mono text-text-secondary">
                Client ID (linear.oauth_client_id)
              </label>
              <input
                id="settings-linear-oauth-client-id"
                data-testid="linear-oauth-client-id-input"
                type="text"
                value={clientIDDraft}
                onChange={(e) => {
                  setClientIDDraft(e.target.value);
                  setCustomOAuthError("");
                  setOAuthError("");
                }}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    e.preventDefault();
                    void handleSaveCustomOAuth();
                  }
                }}
                placeholder="Built-in HexoKit OAuth app"
                spellCheck={false}
                autoComplete="off"
                className={`${textSettingInputClass} w-full`}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <label htmlFor="settings-linear-oauth-redirect-uri" className="text-[10px] font-mono text-text-secondary">
                Redirect URI (linear.oauth_redirect_uri)
              </label>
              <input
                id="settings-linear-oauth-redirect-uri"
                data-testid="linear-oauth-redirect-uri-input"
                type="text"
                value={redirectURIDraft}
                onChange={(e) => {
                  setRedirectURIDraft(e.target.value);
                  setCustomOAuthError("");
                  setOAuthError("");
                }}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    e.preventDefault();
                    void handleSaveCustomOAuth();
                  }
                }}
                placeholder={status?.oauth_redirect_uri || "https://shll.ai/oauth/linear/callback/"}
                spellCheck={false}
                autoComplete="off"
                className={`${textSettingInputClass} w-full`}
              />
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              <button
                type="button"
                data-testid="linear-oauth-custom-save"
                disabled={savingCustomOAuth}
                onClick={() => void handleSaveCustomOAuth()}
                className={settingsButtonClass}
              >
                {savingCustomOAuth ? "Applying…" : "Apply custom app"}
              </button>
            </div>
            <TextSettingError error={customOAuthError} />
          </div>
        )}

        {/* Primary OAuth action */}
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            data-testid="linear-oauth-connect-btn"
            disabled={startingOAuth}
            onClick={() => void handleStartOAuth()}
            className={`${SETTINGS_CONTROL_H} px-3 rounded border border-accent-green/60 bg-accent-green/10 text-accent-green hover:bg-accent-green/20 disabled:opacity-50 text-xs font-medium transition-colors cursor-pointer`}
          >
            {startingOAuth ? "Starting Linear OAuth…" : "Connect with Linear (OAuth)"}
          </button>
          <span className="text-[10px] text-text-secondary">
            {accounts.length > 0
              ? "Works locally & on remote VMs · add another org or reconnect"
              : "Works locally & on remote VMs · 1-click copy & paste"}
          </span>
        </div>

        <TextSettingError error={oauthError} />

        {/* Streamlined 2-step Copy -> Paste completion panel */}
        {pendingOAuth && (
          <div
            data-testid="linear-oauth-pending"
            className="rounded border border-accent-green/40 bg-bg-inset/60 px-2.5 py-2 flex flex-col gap-2"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-[11px] font-medium text-text-primary">
                1. Approve HexoKit in Linear · 2. Copy callback URL &amp; paste below
              </span>
              <a
                href={pendingOAuth.authorize_url}
                target="_blank"
                rel="noopener noreferrer"
                data-testid="linear-oauth-authorize-link"
                className="text-[11px] font-mono text-accent-green hover:underline"
              >
                Open Linear authorization ↗
              </a>
            </div>
            <div className="text-[10px] font-mono text-text-secondary break-all">
              Callback: {pendingOAuth.redirect_uri}
            </div>
            <form
              data-testid="linear-oauth-paste-fallback"
              onSubmit={(e) => void handleCompleteOAuth(e)}
              className="flex flex-col gap-1.5"
            >
              <label
                htmlFor="settings-linear-oauth-callback"
                className="sr-only"
              >
                Paste the callback URL or authorization code
              </label>
              <div className="flex flex-wrap items-center gap-1.5">
                <input
                  ref={callbackInputRef}
                  id="settings-linear-oauth-callback"
                  data-testid="linear-oauth-callback-input"
                  type="text"
                  value={callbackInput}
                  onChange={(e) => {
                    setCallbackInput(e.target.value);
                    setOAuthError("");
                  }}
                  placeholder="https://shll.ai/oauth/linear/callback/?code=…&state=…"
                  spellCheck={false}
                  autoComplete="off"
                  className={`${textSettingInputClass} flex-1 min-w-[160px]`}
                />
                <button
                  type="submit"
                  data-testid="linear-oauth-complete-btn"
                  disabled={completingOAuth || callbackInput.trim() === ""}
                  className={settingsButtonClass}
                >
                  {completingOAuth ? "Completing…" : "Complete OAuth"}
                </button>
                <button
                  type="button"
                  data-testid="linear-oauth-cancel-btn"
                  disabled={completingOAuth}
                  onClick={() => {
                    setPendingOAuth(null);
                    setCallbackInput("");
                    setOAuthError("");
                  }}
                  className={settingsButtonClass}
                >
                  Cancel
                </button>
              </div>
            </form>
          </div>
        )}

        {/* Secondary collapsible write-only Personal API Key */}
        <div className="border-t border-border/40 pt-2">
          <button
            type="button"
            aria-expanded={apiKeyOpen}
            data-testid="linear-api-key-toggle"
            onClick={() => {
              setApiKeyOpen((v) => !v);
              setApiKeyError("");
            }}
            className="inline-flex items-center gap-1.5 text-xs text-text-secondary hover:text-text-primary transition-colors cursor-pointer"
          >
            <span>{apiKeyOpen ? "▾ Add Personal API Key" : "▸ Add Personal API Key"}</span>
          </button>

          {apiKeyOpen && (
            <form
              data-testid="linear-api-key-form"
              onSubmit={(e) => void handleSaveAPIKey(e)}
              className="mt-2 flex flex-col gap-1.5"
            >
              <label
                htmlFor="settings-linear-api-key"
                className="text-[11px] text-text-secondary"
              >
                Write-only key from Linear → Settings → Security &amp; access. Verified against Linear and stored in the daemon&apos;s state dir (0600); never displayed again.
              </label>
              <div className="flex flex-wrap items-center gap-1.5">
                <input
                  id="settings-linear-api-key"
                  data-testid="linear-api-key-input"
                  type="password"
                  value={apiKeyDraft}
                  onChange={(e) => {
                    setApiKeyDraft(e.target.value);
                    setApiKeyError("");
                  }}
                  placeholder="lin_api_…"
                  spellCheck={false}
                  autoComplete="new-password"
                  className={`${textSettingInputClass} flex-1 min-w-[160px]`}
                />
                <button
                  type="submit"
                  data-testid="linear-api-key-submit"
                  disabled={savingAPIKey || apiKeyDraft.trim() === ""}
                  className={settingsButtonClass}
                >
                  {savingAPIKey ? "Saving…" : "Save API key"}
                </button>
              </div>
              <TextSettingError error={apiKeyError} />
            </form>
          )}
        </div>
      </div>
    </ScopeRow>
  );
}

export const LINEAR_AUTH_ANCHOR_PATH = settingsAnchorPath(SETTINGS_PLACES.linear);
