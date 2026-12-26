import { useCallback, useEffect, useRef, useState } from "react";
import {
  getGigClisStatus,
  getGigQuota,
  installGigCli,
  safeHttpUrl,
  upgradeGigCli,
  type GigCliActionResult,
  type GigClisStatusDocument,
  type GigCliStatusRow,
  type GigQuotaRow,
} from "@/api/client";
import { CliIcon, resolveCliIcon } from "@/components/cli-icons";
import {
  errorMessage,
  primaryButtonClass,
  roleSelectBase,
  SettingsSection,
  smallButtonClass,
} from "@/components/settings-agents-shared";
import { copyToClipboard } from "@/lib/clipboard";
import { formatQuotaReset, formatQuotaWindowDuration, quotaPercentColor } from "@/lib/quota-format";
import { SETTINGS_PLACES } from "@/lib/settings-address";

type ClisState =
  | { status: "loading" }
  | { status: "error"; message: string }
  | { status: "ready"; doc: GigClisStatusDocument };

type RowFeedback = {
  kind: "success" | "error";
  message: string;
};

type InFlightAction = {
  action: "install" | "upgrade";
  target: "cli" | "acp";
};

function authPillSpec(cli: GigCliStatusRow): { label: string; className: string; title?: string } {
  switch (cli.auth.status) {
    case "ready":
      return {
        label: "Ready",
        className: "text-signal-green border-signal-green/60",
        title: cli.auth.method ? `Authenticated via ${cli.auth.method}` : "Authenticated",
      };
    case "unauthenticated":
      return {
        label: "Sign in",
        className: "text-signal-yellow border-signal-yellow/60",
        title: "Authentication required",
      };
    case "not_installed":
      return {
        label: "Not installed",
        className: "text-text-secondary border-border",
      };
    case "unknown":
      return {
        label: "Unknown",
        className: "text-text-secondary border-border",
      };
  }
}

function formatSuccessFeedback(res: GigCliActionResult): string {
  const verb = res.action === "upgrade" ? "Upgraded" : "Installed";
  const target = res.target === "acp" ? "ACP adapter " : "";
  return `${verb} ${target}via ${res.manager}`;
}

function formatFailureFeedback(res: GigCliActionResult): string {
  if (res.error && res.exit_code !== undefined && res.exit_code !== 0) {
    return `${res.error} (exit ${res.exit_code})`;
  }
  if (res.error) return res.error;
  return `Failed with exit code ${res.exit_code ?? 1}`;
}

function actionButtonLabel(
  action: "install" | "upgrade",
  target: "cli" | "acp",
  inFlight: InFlightAction | undefined,
): string {
  if (inFlight && inFlight.target === target && inFlight.action === action) {
    return action === "upgrade" ? "Upgrading…" : "Installing…";
  }
  if (target === "acp") {
    return action === "upgrade" ? "Upgrade ACP" : "Install ACP";
  }
  return action === "upgrade" ? "Upgrade" : "Install";
}

/** Which agent operator runs use, and why a run would fail before it starts. */
function OperatorAgentNote({ cli }: { cli: GigCliStatusRow }) {
  const name = cli.display_name || cli.name;
  const login = cli.auth.login?.join(" ");
  const blocked = cli.auth.status === "unauthenticated" || cli.auth.status === "not_installed";
  return (
    <div
      data-testid="operator-agent-note"
      role="status"
      className={`mb-2.5 text-[11px] leading-relaxed ${blocked ? "text-signal-yellow" : "text-text-secondary"}`}
    >
      Operator runs use {name} unless a workspace sets its own preset. Change it with Machine default above.
      {cli.auth.status === "not_installed" && " It isn't installed, so runs will fail."}
      {cli.auth.status === "unauthenticated" && (
        <>
          {" "}HexoKit found no sign-in for it, so runs will fail unless the workspace&apos;s environment has its API key.
          {login && (
            <>
              {" "}Run <code>{login}</code> on this host.
            </>
          )}
        </>
      )}
      {cli.auth.status === "unknown" && " Its sign-in state can't be checked from here."}
      {cli.auth.status === "ready" &&
        cli.auth.method === "env" &&
        " It is ready through an API key in HexoKit's environment; the workspace's tmux server needs that key too."}
    </div>
  );
}

export function AgentClisSection({
  machineDefault,
  onChanged,
}: {
  machineDefault?: string;
  onChanged?: () => Promise<void> | void;
}) {
  const [state, setState] = useState<ClisState>({ status: "loading" });
  const [quotaByCli, setQuotaByCli] = useState<Record<string, GigQuotaRow>>({});
  const [refreshing, setRefreshing] = useState(false);
  const [selectedMethods, setSelectedMethods] = useState<Record<string, string>>({});
  const [inFlightByCli, setInFlightByCli] = useState<Record<string, InFlightAction>>({});
  const [feedbackByCli, setFeedbackByCli] = useState<Record<string, RowFeedback>>({});
  const [copiedCli, setCopiedCli] = useState<string | null>(null);
  const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const mountedRef = useRef(true);

  const loadStatus = useCallback(async (isRefresh = false) => {
    if (isRefresh) setRefreshing(true);
    try {
      const quotaPromise = getGigQuota().catch(() => null);
      const [doc, quotaDoc] = await Promise.all([getGigClisStatus(), quotaPromise]);
      if (!mountedRef.current) return;
      const nextQuota: Record<string, GigQuotaRow> = {};
      if (quotaDoc?.installed) {
        for (const row of quotaDoc.quotas) {
          nextQuota[row.cli] = row;
        }
      }
      setQuotaByCli(nextQuota);
      setState({ status: "ready", doc });
    } catch (err) {
      if (!mountedRef.current) return;
      setState({ status: "error", message: errorMessage(err) });
    } finally {
      if (mountedRef.current && isRefresh) setRefreshing(false);
    }
  }, []);

  useEffect(() => {
    mountedRef.current = true;
    void loadStatus(false);
    return () => {
      mountedRef.current = false;
      if (copyTimerRef.current !== null) clearTimeout(copyTimerRef.current);
    };
  }, [loadStatus, machineDefault]);

  const handleCopyLogin = useCallback(async (cliName: string, command: string) => {
    const ok = await copyToClipboard(command);
    if (!ok || !mountedRef.current) return;
    setCopiedCli(cliName);
    if (copyTimerRef.current !== null) clearTimeout(copyTimerRef.current);
    copyTimerRef.current = setTimeout(() => {
      if (mountedRef.current) setCopiedCli((prev) => (prev === cliName ? null : prev));
    }, 2000);
  }, []);

  const handleAction = useCallback(
    async (cli: GigCliStatusRow, action: "install" | "upgrade", target: "cli" | "acp") => {
      const chosen = selectedMethods[cli.name] ?? "";
      const method =
        target === "acp"
          ? chosen && cli.install.acp_adapter?.methods?.some((m) => m.manager === chosen)
            ? chosen
            : undefined
          : chosen || undefined;

      setInFlightByCli((prev) => ({ ...prev, [cli.name]: { action, target } }));
      setFeedbackByCli((prev) => {
        const next = { ...prev };
        delete next[cli.name];
        return next;
      });

      try {
        const fn = action === "upgrade" ? upgradeGigCli : installGigCli;
        const res = await fn({
          cli: cli.name,
          ...(method ? { method } : {}),
          ...(target === "acp" ? { acp: true } : {}),
        });
        if (!mountedRef.current) return;

        const failed = Boolean(res.error) || (res.exit_code !== undefined && res.exit_code !== 0);
        if (failed) {
          setFeedbackByCli((prev) => ({
            ...prev,
            [cli.name]: { kind: "error", message: formatFailureFeedback(res) },
          }));
          return;
        }

        setFeedbackByCli((prev) => ({
          ...prev,
          [cli.name]: { kind: "success", message: formatSuccessFeedback(res) },
        }));
        await loadStatus(false);
        await onChanged?.();
      } catch (err) {
        if (!mountedRef.current) return;
        setFeedbackByCli((prev) => ({
          ...prev,
          [cli.name]: { kind: "error", message: errorMessage(err) },
        }));
      } finally {
        if (mountedRef.current) {
          setInFlightByCli((prev) => {
            const next = { ...prev };
            delete next[cli.name];
            return next;
          });
        }
      }
    },
    [loadStatus, onChanged, selectedMethods],
  );

  const operatorCli =
    state.status === "ready" && state.doc.installed
      ? state.doc.clis.find((c) => state.doc.installed && c.name === state.doc.operator_cli)
      : undefined;

  return (
    <SettingsSection
      title="Agent CLIs"
      job="Installed agent CLIs, authentication readiness, and one-click install or upgrade."
      testId="agent-clis-section"
      anchor={SETTINGS_PLACES.agentClis}
      action={
        <button
          type="button"
          onClick={() => void loadStatus(true)}
          disabled={refreshing || state.status === "loading"}
          className={smallButtonClass}
        >
          {refreshing ? "Refreshing…" : "Refresh"}
        </button>
      }
    >
      {state.status === "loading" && (
        <p className="text-xs text-text-secondary">Loading CLIs…</p>
      )}
      {state.status === "error" && (
        <p role="alert" className="text-xs text-signal-red">
          {state.message}
        </p>
      )}
      {state.status === "ready" && !state.doc.installed && (
        <p className="text-xs text-text-secondary">
          gig isn&apos;t installed on this host.
        </p>
      )}
      {state.status === "ready" && state.doc.installed && state.doc.clis.length === 0 && (
        <p className="text-xs text-text-secondary">No agent CLIs reported by gig.</p>
      )}
      {operatorCli && <OperatorAgentNote cli={operatorCli} />}
      {state.status === "ready" && state.doc.installed && state.doc.clis.length > 0 && (
        <div className="divide-y divide-border/40">
          {state.doc.clis.map((cli) => {
            const displayName = cli.display_name || cli.name;
            const homepage = safeHttpUrl(cli.homepage ?? "");
            const authPill = authPillSpec(cli);
            const loginCommand =
              (cli.auth.status === "unauthenticated" || cli.auth.status === "unknown") &&
              cli.auth.login &&
              cli.auth.login.length > 0
                ? cli.auth.login.join(" ")
                : "";
            const methods = cli.install.methods ?? [];
            const acpAdapter = cli.install.acp_adapter;
            const acpMethods = acpAdapter?.methods ?? [];
            const hasInstallControls = methods.length > 0 || acpMethods.length > 0;
            const inFlight = inFlightByCli[cli.name];
            const feedback = feedbackByCli[cli.name];
            const primaryAction: "install" | "upgrade" = cli.installed ? "upgrade" : "install";
            const acpAction: "install" | "upgrade" = acpAdapter?.installed ? "upgrade" : "install";
            const quota = quotaByCli[cli.name];
            const hasQuota = Boolean(quota && quota.available && quota.windows.length > 0);
            const rowReset = hasQuota
              ? formatQuotaReset(quota.reset_at ?? quota.windows[0]?.reset_at)
              : undefined;

            return (
              <div
                key={cli.name}
                data-testid={`agent-cli-row-${cli.name}`}
                className="py-2.5 first:pt-0 last:pb-0 flex flex-col gap-1.5 min-w-0"
              >
                <div className="flex flex-wrap items-center justify-between gap-2 min-w-0">
                  <div className="flex flex-wrap items-center gap-2 min-w-0">
                    <CliIcon
                      cli={resolveCliIcon(cli.icon || cli.name)}
                      size={15}
                      decorative
                      className="text-text-primary"
                    />
                    <span className="text-xs font-medium text-text-primary">
                      {displayName}
                    </span>
                    <code className="text-[11px] text-text-secondary">{cli.name}</code>
                    {cli.verified && (
                      <span className="text-[10px] text-text-secondary">
                        v{cli.verified}
                      </span>
                    )}
                    {homepage && (
                      <a
                        href={homepage}
                        target="_blank"
                        rel="noopener noreferrer"
                        aria-label={`Open ${displayName} homepage`}
                        className="text-[10px] text-accent hover:underline"
                      >
                        homepage ↗
                      </a>
                    )}
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5 shrink-0">
                    <span
                      className={`px-1.5 py-px border rounded text-[10px] ${
                        cli.installed
                          ? "text-text-primary border-border"
                          : "text-text-secondary border-border/60"
                      }`}
                    >
                      {cli.installed ? "Installed" : "Not installed"}
                    </span>
                    <span
                      data-testid={`agent-cli-auth-${cli.name}`}
                      data-auth-status={cli.auth.status}
                      title={authPill.title}
                      className={`px-1.5 py-px border rounded text-[10px] ${authPill.className}`}
                    >
                      {authPill.label}
                    </span>
                  </div>
                </div>

                {hasQuota && quota && (
                  <div
                    data-testid={`agent-cli-quota-${cli.name}`}
                    className="flex flex-wrap items-center gap-2 text-[11px] min-w-0"
                  >
                    <span className="text-text-secondary">Quota:</span>
                    {quota.windows.map((w) => {
                      const dur = formatQuotaWindowDuration(w.window_minutes);
                      const pctColor = quotaPercentColor(w.used_percent);
                      const winReset = w.reset_at ? formatQuotaReset(w.reset_at) : undefined;
                      return (
                        <span
                          key={w.name}
                          title={winReset?.title}
                          className={`px-1.5 py-px border border-border rounded bg-bg-card ${pctColor}`}
                        >
                          {w.name} {Math.round(w.used_percent)}%{dur ? ` (${dur})` : ""}
                        </span>
                      );
                    })}
                    {rowReset && (
                      <span className="text-text-secondary" title={rowReset.title}>
                        {rowReset.label}
                      </span>
                    )}
                    {quota.note && (
                      <span className="text-text-secondary truncate">{quota.note}</span>
                    )}
                  </div>
                )}

                {loginCommand && (
                  <div className="flex flex-wrap items-center gap-2 text-[11px] min-w-0">
                    <span className="text-text-secondary">Sign in:</span>
                    <code className="px-1.5 py-0.5 rounded bg-bg-card border border-border text-text-primary break-all">
                      {loginCommand}
                    </code>
                    <button
                      type="button"
                      onClick={() => void handleCopyLogin(cli.name, loginCommand)}
                      className={smallButtonClass}
                    >
                      {copiedCli === cli.name ? "Copied" : "Copy"}
                    </button>
                  </div>
                )}

                {hasInstallControls && (
                  <div className="flex flex-wrap items-center gap-2 min-w-0">
                    {methods.length > 1 && (
                      <select
                        aria-label={`Install method for ${displayName}`}
                        value={selectedMethods[cli.name] ?? ""}
                        disabled={Boolean(inFlight)}
                        onChange={(e) =>
                          setSelectedMethods((prev) => ({
                            ...prev,
                            [cli.name]: e.target.value,
                          }))
                        }
                        className={roleSelectBase}
                      >
                        <option value="">Auto</option>
                        {methods.map((m) => (
                          <option key={m.manager} value={m.manager}>
                            {m.manager}
                          </option>
                        ))}
                      </select>
                    )}
                    {methods.length > 0 && (
                      <button
                        type="button"
                        disabled={Boolean(inFlight)}
                        onClick={() => void handleAction(cli, primaryAction, "cli")}
                        className={cli.installed ? smallButtonClass : primaryButtonClass}
                      >
                        {actionButtonLabel(primaryAction, "cli", inFlight)}
                      </button>
                    )}
                    {acpAdapter && acpMethods.length > 0 && (
                      <button
                        type="button"
                        disabled={Boolean(inFlight)}
                        title={
                          acpAdapter.binary
                            ? `ACP adapter binary: ${acpAdapter.binary}`
                            : undefined
                        }
                        onClick={() => void handleAction(cli, acpAction, "acp")}
                        className={smallButtonClass}
                      >
                        {actionButtonLabel(acpAction, "acp", inFlight)}
                      </button>
                    )}
                  </div>
                )}

                {feedback && (
                  <p
                    role={feedback.kind === "error" ? "alert" : "status"}
                    className={`text-[11px] break-words ${
                      feedback.kind === "error" ? "text-signal-red" : "text-signal-green"
                    }`}
                  >
                    {feedback.message}
                  </p>
                )}
              </div>
            );
          })}
        </div>
      )}
      {state.status === "ready" &&
        state.doc.installed &&
        (state.doc.warnings?.length ?? 0) > 0 && (
          <div role="status" className="text-[10px] text-signal-yellow space-y-0.5">
            {state.doc.warnings?.map((w) => (
              <p key={w}>{w}</p>
            ))}
          </div>
        )}
    </SettingsSection>
  );
}
